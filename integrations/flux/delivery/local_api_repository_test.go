//go:build linux && localapi

package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Use the public example, opting in to both a distinct writer identity
// and placement on the synthetic control plane. No real cluster is involved.
func (a localAPI) repository(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	k := a.binding(t, "isolated")
	k.config.Charts = oci
	f, err := intent.Split(k.config)
	must(t, err)
	doc, err := os.ReadFile("/examples/console.yaml")
	must(t, err)
	doc = bytes.Replace(doc, []byte("access: read"), []byte("access: write"), 1)
	f["ui.yaml"] = bytes.Replace(doc, []byte("  values:\n"), []byte("  values:\n    tolerateControlPlane: true\n"), 1)
	k.config, err = f.Compile()
	must(t, err)
	name, app, ok := k.config.RepositoryClient()
	if !ok || name != "console" || app.Repository.Access != "write" {
		t.Fatal("missing protected fixture")
	}

	// Match the ordering of Reconcile. Plan both bindings before the first
	// write, and require separate authorization even after core delivery.
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	state := reconcile.State{Machines: map[string]reconcile.Machine{"beacon": {Ready: true, Healthy: true, Memory: &reconcile.Capacity{AllocatableMiB: 1024, RequestedMiB: 512}}}}
	writer := localSSHKey(t)
	defer clear(writer)
	p, err := k.planRepository(ctx, writer, state)
	must(t, err)
	if p.first != 0 || len(p.objects) != 14 || len(p.summary) == 0 {
		t.Fatal("unexpected protected installation plan")
	}
	must(t, k.authorize(false, changes, nil, func(intent.Config, string, []string) bool { return true }))
	for _, change := range changes {
		must(t, k.apply(ctx, change))
	}
	a.verify(t, &k)
	var out Result
	if err := k.deliverRepository(ctx, p, nil, false, &out); err == nil || len(out.Applied) > 0 {
		t.Fatal("core approval granted repository access")
	}

	// Emulate only the controller writes after successful real admissions.
	// The full scan, UID, consent, readiness and boundary checks stay active.
	observer := k
	k.request = func(ctx context.Context, method, path string, data []byte) ([]byte, error) {
		b, err := a.request(ctx, method, path, data)
		if err != nil || method != "POST" {
			return b, err
		}
		var receipt struct{ Kind string }
		must(t, json.Unmarshal(b, &receipt))
		switch receipt.Kind {
		case "OCIRepository":
			source := p.objects[1]
			live, err := observer.get(ctx, source)
			must(t, err)
			if current(live, source.Kind, "") {
				t.Fatal("unobserved OCI source accepted")
			}
			a.ready(t, &observer, source)
		case "Kustomization":
			a.ready(t, &observer, p.objects[len(p.objects)-1])
			a.release(t, &observer)
		}
		return b, nil
	}
	prompts := 0
	confirm := func(c intent.Config, rev string, summary []string) bool {
		prompts++
		return c.Cluster == k.config.Cluster && rev == k.revision && reflect.DeepEqual(summary, p.summary)
	}
	must(t, k.deliverRepository(ctx, p, confirm, false, &out))
	k.request = a.request
	if prompts != 1 || len(out.Applied) != len(p.objects) || out.Pending != "" {
		t.Fatal("incomplete or unapproved protected installation")
	}
	resumed, err := k.planRepository(ctx, writer, state)
	must(t, err)
	if resumed.first != len(p.objects) || len(resumed.summary) != 0 {
		t.Fatal("protected binding was not idempotent")
	}
	a.repositoryPermissions(t, k.config)
	a.dryRunDeployment(t, &k)
	a.repositoryEvidence(t, &k, p)
}

func (a localAPI) release(t *testing.T, k *client) {
	t.Helper()
	o := flux.RepositoryRelease(k.config)
	syncNS := k.config.GitOps.SyncNamespace
	o.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.RepositoryBinding, "kustomize.toolkit.fluxcd.io/namespace": syncNS}
	// Impersonate the dedicated Kustomization subject for this single create.
	_, err := a.run(t.Context(), encode(t, o), "create", "--as=system:serviceaccount:"+syncNS+":"+flux.RepositoryBinding,
		"--validate=strict", "--field-manager=kustomize-controller", "-f", "-")
	must(t, err)
	live, err := k.get(t.Context(), o)
	must(t, err)
	expected, err := declared(o)
	must(t, err)
	if !reflect.DeepEqual(live["spec"], expected["spec"]) {
		t.Fatal("admission changed the isolated HelmRelease spec")
	}
	a.ready(t, k, o)
}

func (a localAPI) repositoryPermissions(t *testing.T, c intent.Config) {
	t.Helper()
	const ns = flux.RepositoryNamespace
	const helm = "helm.toolkit.fluxcd.io"
	syncNS, apps := c.GitOps.SyncNamespace, c.GitOps.WorkloadNamespace
	name, _, _ := c.RepositoryClient()
	a.checkAccess(t, apps, releaseAccount, apps, "create", "apps", "deployments", true)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", helm, "helmreleases", true)
	a.checkAccess(t, syncNS, flux.RepositoryBinding, ns, "create", helm, "helmreleases", true)
	// There is no separate mount permission. Test both direct Pod creation
	// and entry points that can place a pod template or access a running Pod.
	for _, subject := range [][2]string{{syncNS, flux.Reconciler}, {apps, releaseAccount}, {ns, name}} {
		for _, item := range [][3]string{
			{"create", "", "pods"}, {"create", "", "replicationcontrollers"},
			{"get", "", "pods/exec"}, {"create", "", "pods/exec"}, {"create", "", "pods/attach"},
			{"patch", "", "pods/ephemeralcontainers"}, {"update", "", "pods/ephemeralcontainers"},
			{"create", "apps", "deployments"}, {"patch", "apps", "deployments"}, {"create", "apps", "statefulsets"},
			{"create", "apps", "daemonsets"}, {"create", "apps", "replicasets"}, {"create", "batch", "jobs"},
			{"create", "batch", "cronjobs"}, {"create", helm, "helmreleases"}, {"create", "rbac.authorization.k8s.io", "rolebindings"},
			{"list", "", "secrets"}, {"watch", "", "secrets"},
		} {
			a.checkAccess(t, subject[0], subject[1], ns, item[0], item[1], item[2], false)
		}
		for _, secret := range []string{flux.RepositoryReader, flux.RepositoryWriter} {
			a.namedAccess(t, subject[0], subject[1], ns, "get", "", "secrets", secret, false)
		}
	}
	// Top-level create is restricted by namespace, never by Deployment name.
	for _, target := range []string{ns, syncNS, apps, "default"} {
		a.checkAccess(t, ns, flux.RepositoryInstaller, target, "create", "apps", "deployments", target == ns)
	}
	a.checkAccess(t, ns, flux.RepositoryInstaller, ns, "create", "", "pods", false)
	a.checkAccess(t, ns, flux.RepositoryInstaller, ns, "create", "rbac.authorization.k8s.io", "roles", false)
	a.namedAccess(t, ns, name, syncNS, "get", "", "secrets", flux.KeySecret, false)
	for group, resource := range map[string]string{"source.toolkit.fluxcd.io": "gitrepositories", "kustomize.toolkit.fluxcd.io": "kustomizations"} {
		a.namedAccess(t, ns, name, syncNS, "get", group, resource, flux.Binding, true)
		a.namedAccess(t, ns, name, syncNS, "get", group, resource, flux.RepositoryBinding, false)
		for _, verb := range []string{"patch", "update", "delete"} {
			a.namedAccess(t, ns, name, syncNS, verb, group, resource, flux.Binding, false)
		}
		a.checkAccess(t, ns, name, syncNS, "create", group, resource, false)
		a.checkAccess(t, ns, name, syncNS, "list", group, resource, false)
	}
}

// A dry-run admission exercises the same protected Secret reference for
// each principal. No Deployment, Pod or actual volume mount is created.
func (a localAPI) dryRunDeployment(t *testing.T, k *client) {
	t.Helper()
	const ns = flux.RepositoryNamespace
	name, app, _ := k.config.RepositoryClient()
	image, _ := app.RepositoryImage()
	labels := obj{"app": name}
	pod := obj{
		"serviceAccountName": name,
		"securityContext":    obj{"runAsNonRoot": true, "seccompProfile": obj{"type": "RuntimeDefault"}},
		"volumes":            []obj{{"name": "writer", "secret": obj{"secretName": flux.RepositoryWriter}}},
		"containers": []obj{{
			"name": "dashboard", "image": image,
			"volumeMounts":    []obj{{"name": "writer", "mountPath": "/var/run/chomage/writer", "readOnly": true}},
			"securityContext": obj{"allowPrivilegeEscalation": false, "capabilities": obj{"drop": []string{"ALL"}}},
		}},
	}
	deployment := kubernetes.Resource("apps/v1", "Deployment", ns, name, obj{"spec": obj{
		"selector": obj{"matchLabels": labels}, "template": obj{"metadata": obj{"labels": labels}, "spec": pod},
	}})
	g := k.config.GitOps
	for _, s := range [][2]string{{ns, flux.RepositoryInstaller}, {g.SyncNamespace, flux.Reconciler}, {g.WorkloadNamespace, releaseAccount}, {ns, name}} {
		_, err := a.run(t.Context(), encode(t, deployment), "create", "--dry-run=server", "--as=system:serviceaccount:"+s[0]+":"+s[1], "--validate=strict", "-f", "-")
		if s[1] == flux.RepositoryInstaller {
			must(t, err)
		} else if err == nil || err.Error() != "local kubectl create (Forbidden)" {
			t.Fatalf("expected a forbidden Deployment for %s/%s, got %v", s[0], s[1], err)
		}
	}
	if live, err := k.get(t.Context(), deployment); err != nil || live != nil {
		t.Fatal("dry run persisted a workload", err)
	}
}

func (a localAPI) repositoryEvidence(t *testing.T, k *client, p repositoryPlan) {
	t.Helper()
	ctx := t.Context()
	check := func(wantPending bool) {
		t.Helper()
		pending, err := k.repositoryReady(ctx, p)
		if err != nil || (pending != "") != wantPending {
			t.Fatal("protected release evidence mismatch", pending, err)
		}
	}
	release := flux.RepositoryRelease(k.config)
	wrong := "sha256:" + strings.Repeat("c", 64)
	source := p.objects[1]
	a.patch(t, source, obj{"status": obj{"artifact": obj{"revision": wrong}}}, "--subresource=status")
	check(true)
	a.ready(t, k, source)
	a.patch(t, release, obj{"status": obj{"lastAttemptedRevisionDigest": wrong}}, "--subresource=status")
	check(true)
	a.ready(t, k, release)
	check(false)
	// Ready on the expected digest still cannot authorize a different
	// installer identity in the admitted release.
	a.patch(t, release, obj{"spec": obj{"serviceAccountName": "different"}})
	if _, err := k.repositoryReady(ctx, p); !errors.Is(err, errBoundary) {
		t.Fatal("accepted a different protected installer", err)
	}
	a.patch(t, release, obj{"spec": obj{"serviceAccountName": flux.RepositoryInstaller}})
	a.ready(t, k, release)
	check(false)
	// An additional RoleBinding with a different name must block readiness.
	extra := kubernetes.Resource(rbac, "RoleBinding", flux.RepositoryNamespace, "unexpected", obj{
		"roleRef":  obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": flux.RepositoryInstaller},
		"subjects": []obj{{"kind": "ServiceAccount", "name": flux.RepositoryInstaller, "namespace": flux.RepositoryNamespace}},
	})
	_, err := a.run(ctx, encode(t, extra), "create", "-f", "-", "--validate=strict")
	must(t, err)
	if _, err := k.repositoryReady(ctx, p); !errors.Is(err, errBoundary) {
		t.Fatal("accepted additional protected binding", err)
	}
}
