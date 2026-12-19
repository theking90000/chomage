package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking/operator"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type client struct {
	operatorIdentity []byte
	access           observe.Access
	config           intent.Config
	approval         approval
	uids             map[string]string
	revision         string
	verifyRevision   func(context.Context) error
	command          func(context.Context, []byte, ...string) ([]byte, error)
}

type bounded struct{ b bytes.Buffer }

// kubectl exited without confirming whether the API received the request.
var errRequest = errors.New("Kubernetes request failed")

func requestError(diag []byte) error {
	// Never include raw stderr. It can contain a manifest or Secret.
	for _, status := range []string{
		"Forbidden", "NotFound", "Invalid", "Unauthorized", "AlreadyExists",
		"Conflict", "BadRequest", "x509", "ValidationError", "no matches for kind",
	} {
		if bytes.Contains(diag, []byte(status)) {
			return fmt.Errorf("Kubernetes request failed (%s)", status)
		}
	}
	for _, reason := range []string{
		"TooManyRequests", "ServiceUnavailable", "timeout", "deadline exceeded",
		"connection refused", "connection reset", "EOF", "failed to download openapi",
	} {
		if bytes.Contains(diag, []byte(reason)) {
			return fmt.Errorf("%w (%s)", errRequest, reason)
		}
	}
	return errRequest
}

func (w *bounded) Write(p []byte) (int, error) {
	if len(p) > 4<<20-w.b.Len() {
		return 0, errors.New("excessive Kubernetes response")
	}
	return w.b.Write(p)
}

func (k client) kubectl(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if k.command != nil {
		return k.command(ctx, in, args...)
	}
	if err := k.access.Recheck(k.config); err != nil {
		return nil, observe.ErrProfile
	}
	path, name, err := k.access.KubernetesProfile()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "kubectl-1.37", append([]string{"--kubeconfig", path, "--context", name, "--request-timeout=12s"}, args...)...)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return nil, errors.New("kubectl-1.37 unavailable")
	}
	cmd.Dir = "/"
	cmd.Env = operator.Environment(ctx, []string{"LC_ALL=C", "KUBECONFIG=" + path, "HOME=/nonexistent"})
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	var out, diag bounded
	cmd.Stdout, cmd.Stderr = &out, &diag
	err = cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w (%s)", errRequest, ctx.Err())
		}
		return nil, requestError(diag.b.Bytes())
	}
	if diag.b.Len() != 0 {
		return nil, errors.New("unexpected Kubernetes diagnostic")
	}
	return out.b.Bytes(), nil
}
func (k client) get(ctx context.Context, o kubernetes.Object) (map[string]any, error) {
	kind := strings.ToLower(o.Kind)
	if group, _, ok := strings.Cut(o.APIVersion, "/"); ok {
		kind += "." + group
	}
	args := []string{"get", kind, o.Metadata.Name, "--ignore-not-found", "--output=json", "--show-managed-fields"}
	if o.Metadata.Namespace != "" {
		args = append(args, "--namespace", o.Metadata.Namespace)
	}
	b, err := k.kubectl(ctx, nil, args...)
	defer clear(b)
	if err != nil {
		return nil, fmt.Errorf("read %s %s, %w", o.Kind, o.Metadata.Name, err)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	var live map[string]any
	if json.Unmarshal(b, &live) != nil || !sameObject(o, live) {
		return nil, errors.New("unexpected response identity from Kubernetes")
	}
	return live, nil
}
func sameObject(o kubernetes.Object, live kubernetes.Fields) bool {
	m := child(live, "metadata")
	return live["apiVersion"] == o.APIVersion && live["kind"] == o.Kind && m["name"] == o.Metadata.Name &&
		field(m, "namespace") == o.Metadata.Namespace && m["deletionTimestamp"] == nil &&
		intent.UUID(field(m, "uid")) && field(m, "resourceVersion") != ""
}
func child(m map[string]any, k string) map[string]any {
	v, _ := m[k].(map[string]any)
	return v
}
func field(m map[string]any, path ...string) string {
	for i, k := range path {
		if i == len(path)-1 {
			v, _ := m[k].(string)
			return v
		}
		m = child(m, k)
	}
	return ""
}
func (k client) checkUID(ctx context.Context) error {
	o := kubernetes.Resource("v1", "Namespace", "", "kube-system", nil)
	live, err := k.get(ctx, o)
	if err != nil {
		return fmt.Errorf("cannot verify cluster identity, %w", err)
	}
	if field(live, "metadata", "uid") != k.config.Cluster.Trust.SystemUID {
		return errors.New("cluster identity changed or unavailable")
	}
	return nil
}
