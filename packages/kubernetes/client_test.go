package kubernetes_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/chart"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/flux"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/secrets"
	"github.com/theking90000/chomage/runner"
)

func offline(t *testing.T) context.Context {
	server := httptest.NewServer(nil)
	server.Close()
	config := []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster: {server: %q}
contexts:
- name: test
  context: {cluster: test, user: test}
current-context: test
users:
- name: test
  user: {}
`, server.URL))
	return kubernetes.WithKubeconfig(resources.WithKubeconfig(t.Context(), config), config)
}

func TestOfflineClusterPreservesInspection(t *testing.T) {
	ctx, cancel := context.WithTimeout(offline(t), 5*time.Second)
	defer cancel()
	const inspection = "TalosEnrollment/node: inspect Machine/node as root: permission denied"
	sibling := kubernetes.Reconciler(func(context.Context, dynamic.Interface) (base.Result, error) {
		return base.Result{State: base.Blocked, Message: inspection}, nil
	})
	root := compose.Sequential{compose.Group{sibling, flux.New(), chart.Publish(), chart.New(), secrets.New()}}
	result, err := runner.RunUntilSettled(ctx, root, time.Second)
	if err != nil || result.State != base.Blocked || !strings.Contains(result.Message, inspection) ||
		!strings.Contains(result.Message, "Kubernetes API unavailable") {
		t.Fatalf("lost inspection result: %+v, %v", result, err)
	}
}

func TestKubernetesRequestFailures(t *testing.T) {
	ctx := offline(t)
	failure := errors.New("invalid certificate")
	request := func(cause error) kubernetes.Reconciler {
		return func(context.Context, dynamic.Interface) (base.Result, error) {
			dial := fmt.Errorf("connect Kubernetes API: %w", cause)
			req := &url.Error{Op: "Get", URL: "https://kubernetes.default.svc", Err: errors.Join(dial)}
			return base.Result{}, fmt.Errorf("get Deployment: %w", req)
		}
	}
	if r, err := request(context.DeadlineExceeded).Reconcile(ctx); err != nil || r.State != base.Unknown {
		t.Fatalf("timeout: %+v %v", r, err)
	}
	// WireGuard's userspace TCP stack drops the underlying syscall errno.
	refused := &net.OpError{Op: "connect", Net: "tcp", Err: errors.New("connection was refused")}
	if r, err := request(refused).Reconcile(ctx); err != nil || r.State != base.Unknown || !strings.Contains(r.Message, refused.Error()) {
		t.Fatalf("WireGuard refusal: %+v %v", r, err)
	}
	if _, err := request(failure).Reconcile(ctx); !errors.Is(err, failure) {
		t.Fatalf("lost failure: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := request(context.DeadlineExceeded).Reconcile(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
}
