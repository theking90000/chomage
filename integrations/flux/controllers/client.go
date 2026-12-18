package controllers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking/operator"
)

var errAPI = errors.New("cannot verify Kubernetes response or controller installation request")

// Only these collections can ever receive a create request.
var collections = map[string]string{
	"Namespace":                "/api/v1/namespaces",
	"ResourceQuota":            "/api/v1/namespaces/flux-system/resourcequotas",
	"Service":                  "/api/v1/namespaces/flux-system/services",
	"ServiceAccount":           "/api/v1/namespaces/flux-system/serviceaccounts",
	"Deployment":               "/apis/apps/v1/namespaces/flux-system/deployments",
	"NetworkPolicy":            "/apis/networking.k8s.io/v1/namespaces/flux-system/networkpolicies",
	"CustomResourceDefinition": "/apis/apiextensions.k8s.io/v1/customresourcedefinitions",
	"ClusterRole":              "/apis/rbac.authorization.k8s.io/v1/clusterroles",
	"ClusterRoleBinding":       "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings",
}

type cluster interface {
	state(context.Context) (reconcile.State, error)
	get(context.Context, string) (object, error)
	create(context.Context, object, bool) (object, error)
	grant(context.Context, string, []object, bool) (object, error)
}

type client struct {
	c      intent.Config
	access observe.Access
}

type bounded struct{ buf bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if len(p) > 16<<20-b.buf.Len() {
		return 0, errAPI
	}
	return b.buf.Write(p)
}

func command(ctx context.Context, tool string, env []string, data []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return nil, errAPI
	}
	var result bounded
	cmd.Dir, cmd.Env = "/", env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &result, io.Discard
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errAPI
	}
	return result.buf.Bytes(), nil
}

func (k client) state(ctx context.Context) (reconcile.State, error) {
	d, err := k.access.Live(ctx, k.c)
	if len(d.Issues) > 0 {
		return reconcile.State{}, errPlatform
	}
	return d.State, err
}

func (k client) get(ctx context.Context, path string) (object, error) {
	return k.raw(ctx, nil, "get", "--raw", path)
}

func (k client) create(ctx context.Context, doc object, preview bool) (object, error) {
	path, ok := collections[field(doc, "kind")]
	if !ok {
		return nil, errAPI
	}
	path += "?fieldManager=" + manager + "&fieldValidation=Strict"
	if preview {
		path += "&dryRun=All"
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, errAPI
	}
	return k.raw(ctx, b, "create", "--raw", path, "-f", "-")
}

// Only the two pinned cluster-wide bindings can receive a JSON Patch.
func (k client) grant(ctx context.Context, key string, patch []object, preview bool) (object, error) {
	if key != helmCRB && key != adminCRB {
		return nil, errAPI
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return nil, errAPI
	}
	args := []string{"patch", "clusterrolebindings.v1.rbac.authorization.k8s.io", key[len("ClusterRoleBinding/"):],
		"--type=json", "--patch-file=/dev/stdin", "--field-manager=" + manager, "--show-managed-fields=true", "-o=json"}
	if preview {
		args = append(args, "--dry-run=server")
	}
	return k.raw(ctx, b, args...)
}

func (k client) raw(ctx context.Context, data []byte, args ...string) (object, error) {
	// Recheck both dedicated files and their certificate lifetimes before
	// every request. Never fall back to a workstation context.
	a := k.access
	if err := a.Recheck(k.c); err != nil {
		return nil, observe.ErrProfile
	}
	path, name, err := a.KubernetesProfile()
	if err != nil {
		return nil, err
	}
	flags := []string{"--kubeconfig", path, "--context", name, "--request-timeout=18s"}
	out, err := command(ctx, "kubectl-1.37", operator.Environment(ctx, []string{"HOME=/nonexistent", "KUBECONFIG=" + path, "LC_ALL=C"}), data, append(flags, args...)...)
	if err != nil {
		return nil, err
	}
	var doc object
	if json.Unmarshal(out, &doc) != nil || len(doc) == 0 {
		return nil, errAPI
	}
	return doc, nil
}
