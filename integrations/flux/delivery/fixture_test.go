package delivery

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const oid = "0123456789012345678901234567890123456789"
const revision = "main@sha1:" + oid
const marker = "SYNTHETIC-PRIVATE"

func testPlatform() coreapi.Application {
	return coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"}, Version: "1.0.0", Digest: "sha256:" + strings.Repeat("d", 64)}
}

type obj = kubernetes.Fields

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	must(t, err)
	return b
}
func serverObject(t *testing.T, o kubernetes.Object) obj {
	t.Helper()
	raw, err := declared(o)
	must(t, err)
	m := child(raw, "metadata")
	id := sha256.Sum256([]byte(key(o)))
	m["uid"] = fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:16])
	m["resourceVersion"] = "100"
	labels := obj{}
	for k := range o.Metadata.Labels {
		labels["f:"+k] = obj{}
	}
	annotations := obj{}
	for k := range o.Metadata.Annotations {
		annotations["f:"+k] = obj{}
	}
	fields := obj{"f:metadata": obj{"f:labels": labels, "f:annotations": annotations}}
	for k := range o.Fields {
		tracked := obj{}
		for sub := range child(raw, k) {
			tracked["f:"+sub] = obj{}
		}
		fields["f:"+k] = tracked
	}
	m["managedFields"] = []any{obj{"fieldsType": "FieldsV1", "manager": manager, "operation": "Update", "apiVersion": o.APIVersion, "fieldsV1": fields}}
	if o.Kind == "Namespace" {
		child(m, "labels")["kubernetes.io/metadata.name"] = o.Metadata.Name
		raw["spec"] = obj{"finalizers": []any{"kubernetes"}}
		raw["status"] = obj{"phase": "Active"}
	}
	if o.Kind == "HelmRelease" {
		m["generation"] = float64(1)

	}
	if fluxKind(o.Kind) {
		m["generation"] = float64(2)
		status := obj{"observedGeneration": float64(2), "conditions": []any{obj{"type": "Ready", "status": "True", "observedGeneration": float64(2)}}}
		raw["status"] = status
		m["finalizers"] = []any{"finalizers.fluxcd.io"}
		spec := child(raw, "spec")
		switch o.Kind {
		case "OCIRepository":
			status["artifact"] = obj{"revision": field(spec, "ref", "digest")}
		case "GitRepository":
			spec["timeout"] = "60s"
			status["artifact"] = obj{"revision": revision}
		case "Kustomization":
			spec["force"] = false
			status["lastAppliedRevision"] = revision
			status["lastAttemptedRevision"] = revision
			if o.Metadata.Name == coreapi.PlatformSource || o.Metadata.Name == coreapi.CRDSource {
				status["lastAppliedRevision"] = testPlatform().Digest
				status["lastAttemptedRevision"] = testPlatform().Digest
			}
			if o.Metadata.Name == coreapi.PlatformSource {
				var entries []any
				for _, component := range flux.PlatformComponents() {
					id := component.Namespace + "_" + component.Name + "_helm.toolkit.fluxcd.io_HelmRelease"
					entries = append(entries, obj{"id": id, "v": "v2"})
				}
				status["inventory"] = obj{"entries": entries}
			}
		}
	}
	return raw
}

func sessionFiles(t *testing.T, c instance.Config) credentials {
	t.Helper()
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	hosts := []byte("git.example.org ssh-ed25519 synthetic\n")
	reader := installReader(t, dir, hosts)
	a, err := lockCredentials(c, dir, reader, hosts)
	must(t, err)
	t.Cleanup(a.close)
	return a
}

type fakeAPI struct {
	mu                       sync.Mutex
	t                        *testing.T
	live                     map[string]obj
	expected                 map[string]kubernetes.Object
	bindings, releases, pods []any
	writes                   []string
	incomplete               bool
}

func exampleApplication() coreapi.Application {
	return coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "example"}, Version: "1.0.0"}
}

func fixture(t *testing.T, mode string, applications bool) (*client, *fakeAPI) {
	t.Helper()
	c := demo(t)
	if applications {
		c.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/product"}}
		c.Applications["example"] = exampleApplication()
	}
	a := sessionFiles(t, c)
	f := &fakeAPI{t: t, live: map[string]obj{}, expected: map[string]kubernetes.Object{}, bindings: []any{}, releases: []any{}}
	k := &client{config: c, credentials: a, revision: oid, request: f.run, verifyRevision: context.Context.Err, verifySource: context.Context.Err}
	must(t, k.bindScope())
	for _, o := range k.desired() {
		f.expected[key(o)] = o
	}
	if !applications {
		repo := kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", coreapi.DefaultWorkloads, flux.Binding, nil)
		f.expected[key(repo)] = repo
	}
	if mode == "core" {
		c.Applications = nil
	}
	if mode != "empty" {
		for _, o := range flux.BindingResources(c, a.identity, a.knownHosts) {
			f.live[key(o)] = serverObject(t, o)
		}
	}
	sys := kubernetes.Resource("v1", "Namespace", "", "kube-system", nil)
	f.expected[key(sys)] = sys
	f.live[key(sys)] = obj{"apiVersion": "v1", "kind": "Namespace", "metadata": obj{"name": "kube-system", "uid": c.Cluster.Trust.SystemUID, "resourceVersion": "1"}}
	return k, f
}

func (f *fakeAPI) run(_ context.Context, method, path string, b []byte) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.t
	if method == "GET" {
		for id, o := range f.expected {
			if path == collection(o)+"/"+o.Metadata.Name {
				if f.live[id] == nil {
					return nil, apierrors.NewNotFound(schema.GroupResource{}, o.Metadata.Name)
				}
				return encode(t, f.live[id]), nil
			}
		}
		var items []any
		var api, kind string
		switch path {
		case "/api/v1/namespaces/chomage-editor/pods?limit=1", "/api/v1/namespaces/chomage-app-console/pods?limit=1":
			items, api, kind = append([]any{}, f.pods...), "v1", "PodList"
		case "/api/v1/namespaces/chomage-editor/replicationcontrollers?limit=1", "/api/v1/namespaces/chomage-app-console/replicationcontrollers?limit=1":
			items, api, kind = []any{}, "v1", "ReplicationControllerList"
		case "/apis/apps/v1/namespaces/chomage-editor/deployments?limit=1", "/apis/apps/v1/namespaces/chomage-app-console/deployments?limit=1":
			items, api, kind = []any{}, "apps/v1", "DeploymentList"
		case "/apis/apps/v1/namespaces/chomage-editor/replicasets?limit=1", "/apis/apps/v1/namespaces/chomage-app-console/replicasets?limit=1":
			items, api, kind = []any{}, "apps/v1", "ReplicaSetList"
		case "/apis/apps/v1/namespaces/chomage-editor/statefulsets?limit=1", "/apis/apps/v1/namespaces/chomage-app-console/statefulsets?limit=1":
			items, api, kind = []any{}, "apps/v1", "StatefulSetList"
		case "/apis/apps/v1/namespaces/chomage-editor/daemonsets?limit=1", "/apis/apps/v1/namespaces/chomage-app-console/daemonsets?limit=1":
			items, api, kind = []any{}, "apps/v1", "DaemonSetList"
		case "/apis/batch/v1/namespaces/chomage-editor/jobs?limit=1", "/apis/batch/v1/namespaces/chomage-app-console/jobs?limit=1":
			items, api, kind = []any{}, "batch/v1", "JobList"
		case "/apis/batch/v1/namespaces/chomage-editor/cronjobs?limit=1", "/apis/batch/v1/namespaces/chomage-app-console/cronjobs?limit=1":
			items, api, kind = []any{}, "batch/v1", "CronJobList"
		case "/api/v1/namespaces/chomage-system/pods", "/api/v1/namespaces/chomage-editor/pods", "/api/v1/namespaces/chomage-updater/pods":
			items, api, kind = append([]any{}, f.pods...), "v1", "PodList"
		case "/api/v1/namespaces/chomage-sync/pods?fieldSelector=spec.serviceAccountName%3Dchomage-extension-sync&limit=1",
			"/api/v1/namespaces/chomage-system/pods?fieldSelector=spec.serviceAccountName%3Dchomage-access&limit=1",
			"/api/v1/namespaces/chomage-apps/pods?fieldSelector=spec.serviceAccountName%3Dchomage-definition-sync&limit=1",
			"/api/v1/namespaces/chomage-system/pods?fieldSelector=spec.serviceAccountName%3Dchomage-permission&limit=1",
			"/api/v1/namespaces/chomage-updater/pods?fieldSelector=spec.serviceAccountName%3Dchomage-updater&limit=1",
			"/api/v1/namespaces/chomage-updater/pods?fieldSelector=spec.serviceAccountName%3Dchomage-image-reflector&limit=1",
			"/api/v1/namespaces/chomage-updater/pods?fieldSelector=spec.serviceAccountName%3Dchomage-updater-install&limit=1",
			"/api/v1/namespaces/chomage-sync/pods?fieldSelector=spec.serviceAccountName%3Dchomage-platform&limit=1", "/api/v1/namespaces/chomage-sync/pods?fieldSelector=spec.serviceAccountName%3Dchomage-crds-install&limit=1", "/api/v1/namespaces/chomage-system/pods?fieldSelector=spec.serviceAccountName%3Dchomage-network&limit=1", "/api/v1/namespaces/chomage-system/pods?fieldSelector=spec.serviceAccountName%3Dchomage-operator&limit=1", "/api/v1/namespaces/chomage-system/pods?fieldSelector=spec.serviceAccountName%3Dchomage-operator-install&limit=1", "/api/v1/namespaces/chomage-sync/pods?fieldSelector=spec.serviceAccountName%3Dchomage-reconcile&limit=1":
			items, api, kind = append([]any{}, f.pods...), "v1", "PodList"
		case "/api/v1/namespaces/chomage-apps/serviceaccounts", "/api/v1/namespaces/chomage-updater/serviceaccounts",
			"/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/chomage-updater/kustomizations",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-updater/roles",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-updater/rolebindings",
			"/apis/helm.toolkit.fluxcd.io/v2/namespaces/chomage-updater/helmreleases",
			"/api/v1/namespaces/chomage-editor/serviceaccounts",
			"/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/chomage-editor/kustomizations",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-editor/roles",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-editor/rolebindings",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-sync/roles",
			"/apis/helm.toolkit.fluxcd.io/v2/namespaces/chomage-editor/helmreleases",
			"/apis/helm.toolkit.fluxcd.io/v2/namespaces/chomage-sync/helmreleases",
			"/apis/chomage.dev/v1/namespaces/chomage-apps/clusters", "/apis/chomage.dev/v1/namespaces/chomage-apps/applications",
			"/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/chomage-sync/kustomizations", "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/chomage-system/kustomizations",
			"/api/v1/namespaces",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-sync/rolebindings",
			"/api/v1/namespaces/chomage-system/serviceaccounts",
			"/api/v1/namespaces/chomage-sync/serviceaccounts",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-apps/roles",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-system/roles",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-system/rolebindings",
			"/apis/helm.toolkit.fluxcd.io/v2/namespaces/chomage-system/helmreleases":
			items = []any{}
			if strings.HasSuffix(path, "/helmreleases") {
				api, kind = "helm.toolkit.fluxcd.io/v2", "HelmReleaseList"
			}
			if strings.HasSuffix(path, "/kustomizations") {
				api, kind = "kustomize.toolkit.fluxcd.io/v1", "KustomizationList"
			}
			for id, o := range f.expected {
				if collection(o) == path {
					api, kind = o.APIVersion, o.Kind+"List"
					if f.live[id] != nil {
						items = append(items, f.live[id])
					}
				}
			}
		case "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings", "/apis/rbac.authorization.k8s.io/v1/rolebindings", "/apis/rbac.authorization.k8s.io/v1/roles":
			items, api, kind = []any{}, rbac, "RoleBindingList"
			if strings.HasSuffix(path, "/clusterrolebindings") {
				kind = "ClusterRoleBindingList"
			}
			if strings.HasSuffix(path, "/roles") {
				kind = "RoleList"
			}
			for _, o := range f.live {
				if o["kind"] == strings.TrimSuffix(kind, "List") {
					items = append(items, o)
				}
			}
		case "/apis/rbac.authorization.k8s.io/v1/namespaces/chomage-apps/rolebindings":
			items = append([]any{}, f.bindings...)
			for _, o := range f.live {
				if o["kind"] == "RoleBinding" && field(o, "metadata", "namespace") == "chomage-apps" {
					items = append(items, o)
				}
			}
			api, kind = rbac, "RoleBindingList"
		case "/apis/helm.toolkit.fluxcd.io/v2/namespaces/chomage-apps/helmreleases", "/apis/helm.toolkit.fluxcd.io/v2/namespaces/chomage-apps/helmreleases?limit=1":
			items, api, kind = f.releases, "helm.toolkit.fluxcd.io/v2", "HelmReleaseList"
		default:
			t.Fatal("unexpected list", path)
		}
		meta := obj{}
		if f.incomplete {
			meta["continue"] = "more"
		}
		return encode(t, obj{"items": items, "apiVersion": api, "kind": kind, "metadata": meta}), nil
	}
	path, params, _ := strings.Cut(path, "?")
	if params != "fieldManager="+manager+"&fieldValidation=Strict" {
		t.Fatal("missing write safeguards")
	}
	if method == "POST" {
		var input obj
		must(t, json.Unmarshal(b, &input))
		id := field(input, "kind") + "/" + field(input, "metadata", "namespace") + "/" + field(input, "metadata", "name")
		o, ok := f.expected[id]
		if !ok || f.live[id] != nil || path != collection(o) {
			t.Fatal("foreign create")
		}
		declared, err := declared(o)
		must(t, err)
		if !reflect.DeepEqual(input, declared) {
			t.Fatal("unexpected manifest")
		}
		f.writes = append(f.writes, "create "+id)
		f.live[id] = serverObject(t, o)
		return encode(t, f.live[id]), nil
	}
	for id, o := range f.expected {
		if path != collection(o)+"/"+o.Metadata.Name {
			continue
		}
		live := f.live[id]
		if method == "PATCH" {
			var patch []obj
			must(t, json.Unmarshal(b, &patch))
			if len(patch) < 3 || !reflect.DeepEqual(patch[:2], conditional(o, live).patch) {
				t.Fatal("missing optimistic concurrency tests")
			}
			if o.Kind == "Role" {
				desired, err := declared(o)
				must(t, err)
				rules := desired["rules"].([]any)
				op := obj{"op": "replace", "path": "/rules", "value": rules}
				if o.Metadata.Name == flux.Reconciler && len(rules) == len(live["rules"].([]any))+1 {
					op = obj{"op": "add", "path": "/rules/-", "value": rules[len(rules)-1]}
				}
				if len(patch) != 4 || !reflect.DeepEqual(patch[2], obj{"op": "test", "path": "/rules", "value": live["rules"]}) ||
					!reflect.DeepEqual(patch[3], op) {
					t.Fatal("wrong role upgrade")
				}
			}
			f.writes = append(f.writes, "patch "+id)
			if len(patch) == 3 && patch[2]["op"] == "replace" && patch[2]["path"] == "/spec/interval" {
				// Apply the actual timing patch so metadata survives the write.
				child(live, "spec")["interval"] = patch[2]["value"]
			} else {
				f.live[id] = serverObject(t, o)
			}
			child(f.live[id], "metadata")["resourceVersion"] = "101"
			return encode(t, f.live[id]), nil
		}
	}
	return nil, errors.New("unexpected command")
}

func (k client) apply(ctx context.Context, a action) error {
	return k.applyGroup(ctx, []action{a})
}

// Initial inspection reads every object before proposing a single write.
// Validate the observed dependencies independently of manifest order.
func (k *client) inspectAll(ctx context.Context, objects []kubernetes.Object) ([]action, error) {
	live, err := k.readAll(ctx, objects)
	if err != nil {
		return nil, err
	}
	return k.planInventory(ctx, objects, live)
}

func installReader(t *testing.T, dir string, hosts []byte) []byte {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	defer clear(priv)
	key, err := ssh.MarshalPrivateKey(priv, "local")
	must(t, err)
	reader := pem.EncodeToMemory(key)
	t.Cleanup(func() { clear(reader) })
	public, err := ssh.NewPublicKey(pub)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "known_hosts"), hosts, 0600))
	must(t, os.WriteFile(filepath.Join(dir, "git-reader.pub"), ssh.MarshalAuthorizedKey(public), 0600))
	return reader
}
