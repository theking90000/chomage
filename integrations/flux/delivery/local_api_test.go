//go:build linux && localapi

package delivery

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Consume only CRDs. No controller, workload, webhook or kubelet runs here.
func (a localAPI) installSchemas(t *testing.T) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/flux", "install", "--export",
		"--components=source-controller,kustomize-controller,helm-controller", "--toleration-keys=node-role.kubernetes.io/control-plane")
	cmd.Env = []string{"HOME=/nonexistent", "KUBECONFIG=/dev/null", "LC_ALL=C"}
	raw, err := cmd.Output()
	must(t, err)
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "808f5c8ccdae6bcddb24aa68df058edd1fe7079c2b96aa76c481d08ec8a0f4fa" {
		t.Fatal("unexpected Flux v2.10.2 export")
	}
	wanted := map[string]bool{"gitrepositories.source.toolkit.fluxcd.io": true, "helmrepositories.source.toolkit.fluxcd.io": true,
		"ocirepositories.source.toolkit.fluxcd.io": true,
		"helmreleases.helm.toolkit.fluxcd.io":      true, "kustomizations.kustomize.toolkit.fluxcd.io": true}
	d := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var o obj
		err := d.Decode(&o)
		if err == io.EOF {
			break
		}
		must(t, err)
		name := field(o, "metadata", "name")
		if o["kind"] != "CustomResourceDefinition" || !wanted[name] {
			continue
		}
		_, err = a.run(t.Context(), encode(t, o), "create", "--field-manager=chomage-flux-install", "--validate=strict", "-f", "-")
		must(t, err)
		_, err = a.run(t.Context(), nil, "wait", "--timeout=15s", "--for=condition=Established", "crd/"+name)
		must(t, err)
		delete(wanted, name)
	}
	if len(wanted) != 0 {
		t.Fatal("missing CRDs")
	}
}

func (a localAPI) binding(t *testing.T) client {
	t.Helper()
	c := demo(t)
	// No Git transport in this test. Only the API server is reachable.
	k := client{request: a.request, revision: oid, verifyRevision: func(ctx context.Context) error { return ctx.Err() }}
	system, err := k.get(t.Context(), kubernetes.Resource("v1", "Namespace", "", "kube-system", nil))
	must(t, err)
	c.Cluster.Trust.SystemUID = field(system, "metadata", "uid")
	ca, err := os.ReadFile(filepath.Join(filepath.Dir(string(a)), "ca.crt"))
	must(t, err)
	block, _ := pem.Decode(ca)
	if block == nil {
		t.Fatal("missing local CA")
	}
	c.Cluster.Trust.KubernetesCA = fmt.Sprintf("sha256:%x", sha256.Sum256(block.Bytes))
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	host, err := ssh.NewPublicKey(pub)
	must(t, err)
	hosts := append([]byte(c.GitOps.Host()+" "), ssh.MarshalAuthorizedKey(host)...)
	reader := installReader(t, dir, hosts)
	k.config = c
	k.verifySource = context.Context.Err
	k.credentials, err = lockCredentials(c, dir, reader, hosts)
	must(t, err)
	t.Cleanup(k.credentials.close)
	return k
}

// Even non-strict clients must see a refusal instead of silent pruning.
func (a localAPI) instanceSchemas(t *testing.T) {
	ctx := t.Context()
	// Seed historical data under permissive definitions in this disposable
	// API. Applying the definitions must leave all previously stored fields readable.
	legacy := map[string]obj{
		"clusters": {"talos": "v1.14.8", "kubernetes": "v1.37.1", "flux": "v2.10.2", "trust": obj{"systemUID": "old", "joining": "west", "pending": "installing"}},
		"machines": {"role": "controlplane"},
	}
	schemas := distribution.Schemas()
	for _, name := range []string{"clusters", "machines", "clustermembers"} {
		raw := schemas["core/crds/"+name+".yaml"]
		var schema obj
		must(t, yaml.Unmarshal(raw, &schema))
		version := child(schema, "spec")["versions"].([]any)[0].(obj)
		spec := child(child(child(child(version, "schema"), "openAPIV3Schema"), "properties"), "spec")
		delete(spec, "x-kubernetes-validations")
		if name == "clusters" {
			spec["required"] = []string{"talos", "kubernetes", "flux"}
		}
		apply := func(b []byte) {
			t.Helper()
			_, err := a.run(ctx, b, "apply", "--server-side", "--validate=strict", "-f", "-")
			must(t, err)
		}
		apply(encode(t, schema))
		_, err := a.run(ctx, nil, "wait", "--timeout=15s", "--for=condition=Established", "crd/"+name+".chomage.dev")
		must(t, err)
		if stored := legacy[name]; stored != nil {
			kind := child(child(schema, "spec"), "names")["kind"]
			apply(encode(t, obj{"apiVersion": "chomage.dev/v1", "kind": kind, "metadata": obj{"name": "old", "namespace": "default"}, "spec": stored}))
			apply(raw)
			data, err := a.run(ctx, nil, "get", name+".chomage.dev/old", "-n", "default", "-o", "json")
			must(t, err)
			var got obj
			must(t, json.Unmarshal(data, &got))
			if !reflect.DeepEqual(got["spec"], stored) {
				t.Fatal("lost historical data after schema update", name)
			}
		}
	}
	check := func(kind string, spec obj, valid bool) {
		t.Helper()
		o := obj{"kind": kind, "apiVersion": "chomage.dev/v1", "metadata": obj{"name": "example", "namespace": "default"}, "spec": spec}
		_, err := a.run(ctx, encode(t, o), "create", "--dry-run=server", "--validate=ignore", "-f", "-")
		if (err == nil) != valid {
			t.Fatalf("unexpected %s admission, want valid=%t, err=%v", kind, valid, err)
		}
	}
	cluster := obj{"repository": "ssh://git@git.example.org/group/platform.git", "talos": "v1.14.8", "kubernetes": "v1.37.1", "flux": "v2.10.2"}
	check("Cluster", cluster, true)
	check("Cluster", obj{"talos": "v1.14.8", "kubernetes": "v1.37.1", "flux": "v2.10.2"}, false)
	for _, trust := range []obj{{}, {"systemUID": "untrusted"}, {"pending": "installing", "joining": "west"}} {
		cluster["trust"] = trust
		check("Cluster", cluster, false)
	}
	check("Machine", obj{}, true)
	check("Machine", obj{"provisioning": obj{"address": "192.0.2.10"}}, true)
	check("Machine", obj{"provisioning": obj{}}, false)
	check("Machine", obj{"role": "controlplane"}, false)
	for _, role := range []string{"controlplane", "worker", "other"} {
		check("ClusterMember", obj{"machine": "example", "role": role}, role != "other")
	}
}

func TestLocalAPI(t *testing.T) {
	api := startLocalAPI(t)
	api.installSchemas(t)
	t.Run("instance schemas", api.instanceSchemas)
	t.Run("core-to-helm", func(t *testing.T) {
		k := api.binding(t)
		k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/product"}}
		must(t, k.bindScope())
		for _, o := range k.desired() {
			b, err := api.run(t.Context(), encode(t, o), "create", "-f", "-", "--validate=strict", "--field-manager="+manager, "--output=json", "--show-managed-fields")
			if err != nil {
				t.Errorf("%s: %v", key(o), err)
				continue
			}
			var receipt obj
			must(t, json.Unmarshal(b, &receipt))
			live, err := k.get(t.Context(), o)
			must(t, err)
			assertLocalDefaults(t, o.Kind, live)
			for phase, result := range map[string]obj{"create": receipt, "get": live} {
				if todo, err := inspect(o, result); err != nil || todo != nil {
					t.Errorf("%s %s mismatch, %v", phase, key(o), err)
				}
			}
		}
		api.verify(t, &k)
		// Exercise the real optimistic repair patch on an object that has
		// already acquired its controller finalizer and a Ready status.
		change := api.intervalDrift(t, &k)
		must(t, k.bindScope())
		must(t, k.apply(t.Context(), change))
		api.verify(t, &k)
		api.transition(t, k)
	})
	t.Run("controller-access", api.controllerAccess)
	t.Run("kubernetes-access", api.kubernetesAccess)
}

func (a localAPI) intervalDrift(t *testing.T, k *client) action {
	t.Helper()
	_, err := a.run(t.Context(), encode(t, obj{"spec": obj{"interval": "9m0s"}}),
		"patch", "gitrepository.source.toolkit.fluxcd.io", flux.Binding, "-n", coreapi.DefaultSync,
		"--type=merge", "--patch-file=/dev/stdin", "--field-manager="+manager)
	must(t, err)
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	if len(changes) != 1 || changes[0].create || changes[0].upgrade || changes[0].object.Kind != "GitRepository" {
		t.Fatal("expected a single approved interval repair")
	}
	return changes[0]
}

func assertLocalDefaults(t *testing.T, kind string, actual obj) {
	t.Helper()
	spec := child(actual, "spec")
	if kind == "GitRepository" && spec["timeout"] != "60s" || kind == "Kustomization" && spec["force"] != false {
		t.Errorf("unexpected admission default on %s", kind)
	}
}

// Use the real status subresources to test the guard against controller-style
// writes. The revision is synthetic. No external repository is contacted.
func (a localAPI) report(t *testing.T, k *client) {
	t.Helper()
	for _, o := range k.desired() {
		if !fluxKind(o.Kind) {
			continue
		}
		a.ready(t, k, o)
	}
}

func (a localAPI) patch(t *testing.T, o kubernetes.Object, value obj, flags ...string) {
	t.Helper()
	group, _, _ := strings.Cut(o.APIVersion, "/")
	args := []string{"patch", strings.ToLower(o.Kind) + "." + group, o.Metadata.Name, "--namespace", o.Metadata.Namespace,
		"--field-manager=local-controller", "--type=merge", "--patch-file=/dev/stdin"}
	_, err := a.run(t.Context(), encode(t, value), append(args, flags...)...)
	must(t, err)
}

func (a localAPI) ready(t *testing.T, k *client, o kubernetes.Object) {
	t.Helper()
	a.patch(t, o, obj{"metadata": obj{"finalizers": []string{"finalizers.fluxcd.io"}}})
	live, err := k.get(t.Context(), o)
	must(t, err)
	generation := child(live, "metadata")["generation"]
	now := time.Now().UTC().Format(time.RFC3339)
	status := obj{"observedGeneration": generation, "conditions": []obj{{"type": "Ready", "status": "True", "observedGeneration": generation,
		"lastTransitionTime": now, "reason": "LocalFixture", "message": "Synthetic observation"}}}
	rev := k.fluxRevision(k.revision)
	switch o.Kind {
	case "Kustomization":
		status["lastAttemptedRevision"], status["lastAppliedRevision"] = rev, rev
	default:
		digest := "sha256:" + strings.Repeat("a", 64)
		if o.Kind == "OCIRepository" {
			rev = field(o.Fields, "spec", "ref", "digest")
		}
		status["artifact"] = obj{"revision": rev, "digest": digest, "lastUpdateTime": now, "path": "index", "url": "https://example.invalid/index"}
	}
	a.patch(t, o, obj{"status": status}, "--subresource=status")
}

func (a localAPI) verify(t *testing.T, k *client) {
	t.Helper()
	ctx := t.Context()
	actions, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	if len(actions) != 0 {
		t.Fatal("unexpected repair of an admitted binding")
	}
	pending, err := k.postconditions(ctx, k.revision)
	must(t, err)
	if pending == "" {
		t.Fatal("missing or stale status authorized delivery")
	}
	a.report(t, k)
	pending, err = k.postconditions(ctx, k.revision)
	must(t, err)
	if pending != "" {
		t.Fatal(pending)
	}
}

func (a localAPI) checkAccess(t *testing.T, ns, account, target, verb, group, resource string, want bool) {
	t.Helper()
	a.namedAccess(t, ns, account, target, verb, group, resource, "", want)
}

func (a localAPI) namedAccess(t *testing.T, ns, account, target, verb, group, resource, name string, want bool) {
	t.Helper()
	base, part, _ := strings.Cut(resource, "/")
	sar := obj{"apiVersion": "authorization.k8s.io/v1", "kind": "SubjectAccessReview", "spec": obj{
		"user":               "system:serviceaccount:" + ns + ":" + account,
		"groups":             []string{"system:authenticated", "system:serviceaccounts", "system:serviceaccounts:" + ns},
		"resourceAttributes": obj{"namespace": target, "verb": verb, "group": group, "resource": base, "subresource": part, "name": name},
	}}
	b, err := a.run(t.Context(), encode(t, sar), "create", "--raw=/apis/authorization.k8s.io/v1/subjectaccessreviews", "-f", "-")
	must(t, err)
	var result obj
	must(t, json.Unmarshal(b, &result))
	if result["kind"] != "SubjectAccessReview" || result["apiVersion"] != sar["apiVersion"] ||
		field(result, "status", "evaluationError") != "" || child(result, "status")["allowed"] != want {
		t.Fatalf("%s/%s must have allowed=%v for %s on %s/%s/%s", ns, account, want, verb, target, resource, name)
	}
}

func (a localAPI) transition(t *testing.T, k client) {
	t.Helper()
	ctx := t.Context()
	const syncNS, apps = coreapi.DefaultSync, coreapi.DefaultWorkloads
	const helm = "helm.toolkit.fluxcd.io"
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", "", "configmaps", false)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", helm, "helmreleases", false)
	k.config.Applications["example"] = exampleApplication()
	k.revision = strings.Repeat("b", 40)
	if k.checkScope() == nil {
		t.Fatal("core grant authorized an application")
	}
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	if len(changes) != 1 || !changes[0].upgrade {
		t.Fatal("unexpected upgrade plan")
	}
	must(t, k.bindScope())
	if err := k.apply(ctx, changes[0]); !errors.Is(err, errSourcePending) {
		t.Fatal("stale source did not block upgrade", err)
	}
	a.report(t, &k)

	must(t, k.apply(ctx, changes[0]))
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", helm, "helmreleases", false)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", "chomage.dev", "applications", true)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "get", "", "secrets", false)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", editorapi.Group, "permissions", true)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", coreapi.Group, "permissions", false)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", networkingapi.Group, "networks", true)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", updaterapi.Group, "updatepolicies", true)
	a.checkAccess(t, syncNS, flux.Reconciler, apps, "create", "chomage.dev", "kubernetesaccesses", true)
	a.checkAccess(t, syncNS, flux.Reconciler, syncNS, "create", "rbac.authorization.k8s.io", "roles", false)
	pending, err := k.postconditions(ctx, k.revision)
	must(t, err)
	if pending != "" {
		t.Fatal(pending)
	}
	// Restore the exact rule values through a foreign manager. Matching
	// visible rules cannot substitute for exclusive ownership.
	role := changes[0].object
	for _, rules := range []any{[]obj{}, role.Fields["rules"]} {
		_, err := a.run(ctx, encode(t, obj{"rules": rules}), "patch", "role", flux.Reconciler, "-n", apps,
			"--type=merge", "--patch-file=/dev/stdin", "--field-manager=foreign")
		must(t, err)
	}
	if _, err := k.inspectAll(ctx, k.desired()); !errors.Is(err, errRole) {
		t.Fatal("accepted a role with foreign rule ownership", err)
	}
}

func (a localAPI) request(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	raw, err := os.ReadFile(string(a))
	if err != nil {
		return nil, err
	}
	native, err := observe.NewKubernetes(raw)
	if err != nil {
		return nil, err
	}
	return native.Request(ctx, method, path, body, 4<<20)
}

// Exercise the real RBAC authorizer and digest admission policy with no
// operator, Flux controllers or instance credentials in the test server.
func (a localAPI) controllerAccess(t *testing.T) {
	k := a.binding(t)
	k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]coreapi.Application{coreapi.PlatformName: testPlatform()}
	k.config.Cluster.Operator.SelfUpdate = true
	ctx := t.Context()
	var grant kubernetes.Object
	create := func(o kubernetes.Object) {
		t.Helper()
		// The core binding and platform share the two instance namespaces.
		live, err := k.get(ctx, o)
		must(t, err)
		if live == nil {
			_, err := a.run(ctx, encode(t, o), "create", "-f", "-", "--validate=strict", "--field-manager="+manager)
			if err != nil {
				t.Fatalf("%s: %v", key(o), err)
			}
			live, err = k.get(ctx, o)
			must(t, err)
		}
		if change, err := compareObject(k.config, o, live); err != nil || change != nil {
			t.Fatalf("unrecognized admitted %s: %v", key(o), err)
		}
	}
	for _, o := range k.desired() {
		if (action{object: o}).grantsSelfUpdate() {
			grant = o
			continue
		}
		if o.Kind == "Namespace" || o.Metadata.Name == flux.Operator || o.Metadata.Name == flux.OperatorSync ||
			o.Metadata.Name == flux.NetworkController || o.Metadata.Name == flux.PermissionController || o.Metadata.Name == flux.SelfUpdate ||
			o.Metadata.Name == flux.CRDInstaller || o.Metadata.Name == flux.PermissionRules || o.Metadata.Name == coreapi.CRDSource ||
			o.Kind == "OCIRepository" && o.Metadata.Name == coreapi.PlatformSource {
			create(o)
		}
	}
	const ns, source = coreapi.OperatorNamespace, "source.toolkit.fluxcd.io"
	for _, account := range []string{flux.Operator, flux.NetworkController, flux.PermissionController} {
		a.checkAccess(t, ns, account, coreapi.DefaultWorkloads, "watch", "chomage.dev", "clusters", account != flux.PermissionController)
		a.checkAccess(t, ns, account, coreapi.DefaultWorkloads, "list", "chomage.dev", "machines", account != flux.PermissionController)
		a.checkAccess(t, ns, account, coreapi.DefaultWorkloads, "watch", "chomage.dev", "clustermembers", account == flux.NetworkController)
		a.checkAccess(t, ns, account, coreapi.DefaultSync, "get", "", "secrets", false)
		a.namedAccess(t, ns, account, coreapi.DefaultSync, "get", "kustomize.toolkit.fluxcd.io", "kustomizations", flux.Binding, account == flux.Operator)
	}
	for _, account := range []string{flux.Operator, flux.NetworkController, flux.PermissionController} {
		a.checkAccess(t, ns, account, "", "create", "", "namespaces", false)
		a.checkAccess(t, ns, account, coreapi.DefaultWorkloads, "create", "rbac.authorization.k8s.io", "rolebindings", false)
	}
	const target = coreapi.WorkloadPrefix + coreapi.DefaultNamespace
	for _, o := range flux.WorkloadAccess(k.config.Cluster.Trust.SystemUID, target, "") {
		create(o)
	}
	a.checkAccess(t, coreapi.DefaultWorkloads, target, target, "create", "apps", "deployments", true)
	a.checkAccess(t, coreapi.DefaultWorkloads, target, target, "create", "rbac.authorization.k8s.io", "roles", false)
	a.checkAccess(t, coreapi.DefaultWorkloads, target, target, "delete", "", "persistentvolumeclaims", false)
	a.checkAccess(t, coreapi.DefaultWorkloads, target, coreapi.DefaultWorkloads, "get", "", "secrets", false)
	a.checkAccess(t, coreapi.DefaultWorkloads, target, "", "create", "apiextensions.k8s.io", "customresourcedefinitions", false)
	for _, account := range []string{flux.Operator, flux.NetworkController, flux.PermissionController} {
		for kind, owner := range map[string]string{"Application": flux.Operator, "Network": flux.NetworkController, "Permission": flux.PermissionController} {
			group := distribution.Group(kind)
			resource := distribution.ResourceName(group, kind) + "/status"
			a.checkAccess(t, ns, account, coreapi.DefaultWorkloads, "update", group, resource, account == owner)
			if group != coreapi.Group {
				a.checkAccess(t, ns, account, coreapi.DefaultWorkloads, "update", coreapi.Group, resource, false)
			}
		}
		for _, resource := range []string{"roles", "rolebindings"} {
			a.checkAccess(t, ns, account, coreapi.DefaultSync, "get", "rbac.authorization.k8s.io", resource, account == flux.PermissionController)
			for _, verb := range []string{"create", "patch", "update", "delete", "bind", "escalate"} {
				a.checkAccess(t, ns, account, coreapi.DefaultSync, verb, "rbac.authorization.k8s.io", resource, false)
			}
		}
	}
	a.namedAccess(t, ns, flux.Operator, coreapi.PlatformNamespace, "patch", source, "ocirepositories", coreapi.PlatformSource, false)
	must(t, k.verifySourceGuard(ctx))
	create(grant)
	a.namedAccess(t, ns, flux.Operator, coreapi.PlatformNamespace, "patch", source, "ocirepositories", coreapi.PlatformSource, true)
	a.namedAccess(t, ns, flux.Operator, coreapi.PlatformNamespace, "patch", source, "ocirepositories", flux.Operator, false)
	a.checkAccess(t, ns, flux.Operator, coreapi.PlatformNamespace, "list", source, "ocirepositories", false)
	a.checkAccess(t, ns, flux.Operator, coreapi.PlatformNamespace, "watch", source, "ocirepositories", false)
	a.schemaAccess(t)
}

// Apply a definition under the identity and ownership labels Flux uses.
// The same installer must not take over a definition owned by someone else.
func (a localAPI) schemaAccess(t *testing.T) {
	t.Helper()
	const ns = coreapi.PlatformNamespace
	const group = "apiextensions.k8s.io"
	const resource = "customresourcedefinitions"
	a.namedAccess(t, ns, flux.CRDInstaller, "", "patch", group, resource, "permissions.editor.chomage.dev", true)
	a.namedAccess(t, ns, flux.CRDInstaller, "", "patch", group, resource, "outside.example.org", false)
	a.namedAccess(t, ns, flux.CRDInstaller, "", "delete", group, resource, "permissions.editor.chomage.dev", false)
	a.checkAccess(t, ns, flux.CRDInstaller, ns, "get", "", "secrets", false)
	raw := distribution.Schemas()["editor/crds/permissions.yaml"]
	var schema obj
	must(t, yaml.Unmarshal(raw, &schema))
	child(schema, "metadata")["labels"] = obj{
		"kustomize.toolkit.fluxcd.io/name":      coreapi.CRDSource,
		"kustomize.toolkit.fluxcd.io/namespace": ns,
	}
	apply := func() error {
		_, err := a.run(t.Context(), encode(t, schema), "apply", "--server-side", "--force-conflicts", "--validate=strict",
			"--as=system:serviceaccount:"+ns+":"+flux.CRDInstaller, "--field-manager=kustomize-controller", "-f", "-")
		return err
	}
	must(t, apply())
	must(t, apply())
	_, err := a.run(t.Context(), nil, "wait", "--timeout=15s", "--for=condition=Established", "crd/permissions.editor.chomage.dev")
	must(t, err)
	for _, target := range []string{networkingapi.Group, coreapi.Group} {
		rule := obj{"apiGroups": []string{target}, "resources": []string{"networkmembers"}, "verbs": []string{"list"}}
		permission := obj{"apiVersion": distribution.APIVersion("Permission"), "kind": "Permission", "metadata": obj{"name": "read", "namespace": "default"}, "spec": obj{"application": "console", "rules": []obj{rule}}}
		_, err = a.run(t.Context(), encode(t, permission), "create", "--dry-run=server", "--validate=ignore", "-f", "-")
		if (err == nil) != (target == networkingapi.Group) || err != nil && !strings.Contains(err.Error(), "Forbidden") {
			t.Fatalf("unexpected Permission admission for group %s: %v", target, err)
		}
	}
	_, err = a.run(t.Context(), nil, "label", "crd/permissions.editor.chomage.dev", "--overwrite", "kustomize.toolkit.fluxcd.io/name=foreign")
	must(t, err)
	if err := apply(); err == nil || !strings.Contains(err.Error(), "Forbidden") {
		t.Fatalf("expected refusal to take over a foreign definition, got %v", err)
	}
}

func (a localAPI) kubernetesAccess(t *testing.T) {
	ctx := t.Context()
	k := a.binding(t)
	raw := distribution.Schemas()["core/crds/kubernetesaccesses.yaml"]
	_, err := a.run(ctx, raw, "create", "--validate=strict", "--as=system:serviceaccount:"+coreapi.PlatformNamespace+":"+flux.CRDInstaller, "-f", "-")
	must(t, err)
	_, err = a.run(ctx, nil, "wait", "--timeout=15s", "--for=condition=Established", "crd/kubernetesaccesses.chomage.dev")
	must(t, err)
	k.config.KubernetesAccess = map[string]coreapi.KubernetesAccess{"alice": {Rules: []coreapi.KubernetesRule{{
		Namespaces: []string{"default"}, APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"},
	}}}}
	// Even non-strict clients must be denied a workload mutation.
	unsafe := accessDeclaration(k.config, "unsafe")
	unsafe.Fields["spec"] = obj{"rules": []obj{{
		"namespaces": []string{"default"}, "apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": []string{"patch"},
	}}}
	if _, err := a.run(ctx, encode(t, unsafe), "create", "--dry-run=server", "--validate=ignore", "-f", "-"); err == nil {
		t.Fatal("KubernetesAccess schema allowed workload edits")
	}
	o := accessDeclaration(k.config, "alice")
	o.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
	_, err = a.run(ctx, encode(t, o), "create", "--validate=strict", "-f", "-")
	must(t, err)
	ns, err := k.get(ctx, kubernetes.Resource("v1", "Namespace", "", coreapi.DefaultWorkloads, nil))
	must(t, err)
	k.uids = map[string]string{"Namespace//" + coreapi.DefaultWorkloads: field(ns, "metadata", "uid")}
	reconcile := func(plan bool, changes int) {
		t.Helper()
		must(t, k.bindScope())
		var out Result
		must(t, k.reconcileAccess(ctx, plan, &out))
		if out.Pending != "" || len(out.Proposed) != changes || plan && len(out.Applied) > 0 || !plan && len(out.Applied) != changes {
			t.Fatal("wrong access change count", out)
		}
	}
	reconcile(true, 2)
	if _, err := k.verifyUser(ctx, "alice"); err == nil {
		t.Fatal("issued client before reconciliation")
	}
	reconcile(false, 2)
	reconcile(false, 0)
	uid, err := k.verifyUser(ctx, "alice")
	must(t, err)
	check := func(resource string, allowed bool) {
		t.Helper()
		sar := obj{"apiVersion": "authorization.k8s.io/v1", "kind": "SubjectAccessReview", "spec": obj{
			"user": coreapi.KubernetesUser(uid), "groups": []string{"system:authenticated"},
			"resourceAttributes": obj{"namespace": "default", "verb": "get", "resource": resource},
		}}
		b, err := a.request(ctx, "POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews", encode(t, sar))
		must(t, err)
		var result obj
		must(t, json.Unmarshal(b, &result))
		if child(result, "status")["allowed"] != allowed {
			t.Fatal("unexpected RBAC decision", resource)
		}
	}
	check("pods", true)
	check("secrets", false)
	_, err = a.run(ctx, nil, "delete", "kubernetesaccesses.chomage.dev/alice", "-n", coreapi.DefaultWorkloads)
	must(t, err)
	delete(k.config.KubernetesAccess, "alice")
	reconcile(false, 2)
	reconcile(false, 0)
	check("pods", false)
}
