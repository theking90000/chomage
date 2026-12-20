package delivery

import (
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	bundleSource       = "OCIRepository/chomage-sync/chomage-platform"
	bundleSync         = "Kustomization/chomage-sync/chomage-platform"
	platformApp        = "Application/chomage-apps/chomage"
	operatorDeployment = "Deployment/chomage-system/chomage-operator"
	operatorRelease    = "HelmRelease/chomage-system/chomage-operator"
	schemaSync         = "Kustomization/chomage-sync/chomage-crds"
)

// Supply observations only. None of these objects belongs to k.desired().
func (f *fakeAPI) platformChildren(k *client) {
	live := func(api, kind, ns, name string, spec obj) obj {
		o := kubernetes.Resource(api, kind, ns, name, obj{"spec": spec})
		raw := serverObject(f.t, o)
		child(raw, "metadata")["generation"] = 1
		f.expected[key(o)] = o
		f.live[key(o)] = raw
		return raw
	}
	labels := func(o obj, name, ns string) {
		child(o, "metadata")["labels"] = obj{"kustomize.toolkit.fluxcd.io/name": name, "kustomize.toolkit.fluxcd.io/namespace": ns}
	}
	ready := func(o obj, reason string) {
		o["status"] = obj{"observedGeneration": 1, "conditions": []any{obj{"type": "Ready", "status": "True", "observedGeneration": 1, "reason": reason}}}
	}
	cluster := live(intent.LocalAPIVersion, "Cluster", intent.DefaultWorkloads, k.config.Cluster.Name, obj{"operator": obj{"selfUpdate": k.config.Cluster.Operator.SelfUpdate}})
	labels(cluster, flux.Binding, intent.DefaultSync)
	want := k.config.Applications[intent.PlatformName]
	app := live(intent.LocalAPIVersion, "Application", intent.DefaultWorkloads, intent.PlatformName, obj{"package": obj{"registry": want.Package.Registry, "name": want.Package.Name}, "version": want.Version, "digest": want.Digest})
	labels(app, flux.Binding, intent.DefaultSync)
	ready(app, "Reconciled")
	const ns = intent.OperatorNamespace
	pin := "sha256:" + strings.Repeat("b", 64)
	for _, component := range flux.PlatformComponents() {
		space, name, installer := component.Namespace, component.Name, component.Installer
		chart := live("source.toolkit.fluxcd.io/v1", "OCIRepository", space, name, obj{"ref": obj{"digest": pin}})
		labels(chart, intent.PlatformSource, intent.PlatformNamespace)
		ready(chart, "Succeeded")
		child(chart, "status")["artifact"] = obj{"revision": "1.0.0@" + pin}
		hr := live("helm.toolkit.fluxcd.io/v2", "HelmRelease", space, name, obj{
			"releaseName": name, "serviceAccountName": installer,
			"chartRef": obj{"kind": "OCIRepository", "name": name},
			"install":  obj{"crds": "Skip"}, "upgrade": obj{"crds": "Skip"},
		})
		labels(hr, intent.PlatformSource, intent.PlatformNamespace)
		ready(hr, "Succeeded")
		child(hr, "status")["lastAttemptedRevisionDigest"] = pin
	}
	editorRepo := "registry.example.org/images/editor"
	child(f.live["HelmRelease/chomage-editor/chomage-editor"], "spec")["values"] = obj{"binding": intent.DefaultSync + "/" + flux.Binding, "image": obj{"repository": editorRepo, "digest": pin}}
	container := obj{"name": "editor", "image": editorRepo + "@" + pin}
	deploy := live("apps/v1", "Deployment", flux.Editor, flux.Editor, obj{"replicas": 1, "template": obj{"spec": obj{"serviceAccountName": flux.Editor, "containers": []any{container}}}})
	deploy["status"] = obj{"observedGeneration": 1, "replicas": 1, "readyReplicas": 1, "updatedReplicas": 1, "availableReplicas": 1}
	repo := "registry.example.org/images/operator"
	child(f.live[operatorRelease], "spec")["values"] = obj{"workloadNamespace": intent.DefaultWorkloads, "image": obj{"repository": repo, "digest": pin}}
	for name, account := range map[string]string{flux.Operator: flux.Operator, flux.Operator + "-network": flux.NetworkController, flux.Operator + "-provision": intent.Provisioner} {
		mode := "application"
		if account == flux.NetworkController {
			mode = "network"
		} else if account == intent.Provisioner {
			mode = "provision"
		}
		container := obj{"name": "operator", "image": repo + "@" + pin, "args": []any{mode, intent.DefaultWorkloads}}
		deploy := live("apps/v1", "Deployment", ns, name, obj{"replicas": 1, "template": obj{"spec": obj{"serviceAccountName": account, "containers": []any{container}}}})
		deploy["status"] = obj{"observedGeneration": 1, "replicas": 1, "readyReplicas": 1, "updatedReplicas": 1, "availableReplicas": 1}
	}
}

func TestApplicationHealth(t *testing.T) {
	k, f := fixture(t, "empty", oci)
	k.config.Applications = map[string]intent.Application{
		intent.PlatformName: testPlatform(),
	}
	for _, name := range []string{"ready", "failed", "stale", "changed"} {
		k.config.Applications[name] = intent.Application{Package: intent.Package{Registry: "packages", Name: "http"}, Version: "1.0.0", Values: obj{"count": 2}}
		o := kubernetes.Resource(intent.LocalAPIVersion, "Application", "chomage-apps", name, obj{
			"spec":   obj{"package": obj{"registry": "packages", "name": "http"}, "version": "1.0.0", "values": obj{"count": 2}},
			"status": obj{"observedGeneration": 1, "conditions": []any{obj{"type": "Ready", "status": "True", "observedGeneration": 1}}},
		})
		o.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": "chomage-sync"}
		f.expected[key(o)], f.live[key(o)] = o, serverObject(t, o)
		child(f.live[key(o)], "metadata")["generation"] = 1
	}
	condition(f.live["Application/chomage-apps/failed"], "Ready")["status"] = "False"
	child(f.live["Application/chomage-apps/stale"], "metadata")["generation"] = 2
	child(f.live["Application/chomage-apps/changed"], "spec")["version"] = "2.0.0"
	if got := k.applicationHealth(t.Context()); got == nil || *got != (ApplicationHealth{Ready: 1, Failed: 1, Unknown: 2}) || len(f.writes) > 0 {
		t.Fatal("incorrect Application snapshot", got)
	}
}

func TestPlatformDiagnostics(t *testing.T) {
	for _, test := range []struct {
		name, want string
		stop       stopCode
	}{
		{"healthy", "", ""}, {"recovered", "observe the platform rollout", ""}, {"editor", "Deployment/chomage-editor", blocked}, {"fetch", "GitRepository", ""}, {"apply", "instance Kustomization", ""},
		{"declaration", "Application/chomage", ""}, {"cluster", "stale Cluster", blocked},
		{"local chart", "", ""}, {"foreign namespace", "chart for HelmRelease", blocked}, {"foreign storage", "chart for HelmRelease", blocked},
		{"suspended source", "chomage-operator chart artifact", ""}, {"suspended release", "HelmRelease/chomage-operator", ""},
		{"foreign chart", "unverified Flux ownership", blocked}, {"wrong chart", "chart for HelmRelease", blocked},
		{"observation", "operator to observe", ""}, {"grant", "delegation unavailable", ""},
		{"operator down", "operator unavailable", blocked}, {"artifact", "Chomage OCI artifact", ""},
		{"sync", "platform Kustomization", ""}, {"schema", "retry CRD Kustomization", ""},
		{"stalled", "CRD Kustomization at the selected bundle revision stalled", failed},
		{"old stall", "waiting for CRD Kustomization", ""}, {"release retry", "retry HelmRelease/chomage-operator", ""},
		{"digest", "HelmRelease/chomage-operator", ""}, {"chart", "chomage-operator chart artifact", ""},
		{"wrong mode", "unexpected controller", blocked}, {"wrong namespace", "unexpected controller", blocked},
		{"release namespace", "unexpected workload namespace", blocked},
		{"rollout", "Deployment/chomage-operator-network", ""}, {"failure", "rollout failed", failed},
		{"scheduling", "insufficient schedulable memory", blocked}, {"read", "could not confirm", unknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			k, f := fixture(t, "empty", oci)
			k.config.Registry = "packages"
			k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
			k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
			k.config.Cluster.Operator.SelfUpdate = true
			objects := k.desired()
			for _, o := range objects {
				f.expected[key(o)] = o
				f.live[key(o)] = serverObject(t, o)
			}
			f.platformChildren(k)
			sync := child(f.live[bundleSync], "status")
			app := f.live[platformApp]
			old := func() {
				child(child(f.live[bundleSource], "spec"), "ref")["digest"] = "sha256:" + strings.Repeat("c", 64)
			}
			switch test.name {
			case "recovered":
				condition(app, "Ready")["status"] = "False"
				condition(app, "Ready")["reason"] = "ReconciliationFailed"
			case "fetch":
				old()
				delete(f.live[gitRepo], "status")
				delete(f.live[kustomization], "status")
			case "apply":
				old()
				delete(f.live[kustomization], "status")
			case "declaration":
				old()
				delete(f.live, platformApp)
			case "editor":
				delete(f.live, "Deployment/chomage-editor/chomage-editor")
			case "local chart":
				child(child(f.live[operatorRelease], "spec"), "chartRef")["namespace"] = intent.OperatorNamespace
			case "foreign storage":
				child(f.live[operatorRelease], "spec")["storageNamespace"] = intent.DefaultSync
			case "foreign namespace":
				child(child(f.live[operatorRelease], "spec"), "chartRef")["namespace"] = "unrelated"
			case "suspended source":
				child(f.live["OCIRepository/chomage-system/chomage-operator"], "spec")["suspend"] = true
			case "suspended release":
				child(f.live[operatorRelease], "spec")["suspend"] = true
			case "foreign chart":
				delete(child(f.live["OCIRepository/chomage-system/chomage-operator"], "metadata"), "labels")
			case "wrong chart":
				child(child(f.live[operatorRelease], "spec"), "chartRef")["name"] = "other"
			case "cluster":
				child(child(f.live["Cluster/chomage-apps/"+k.config.Cluster.Name], "spec"), "operator")["selfUpdate"] = false
			case "observation":
				old()
				child(app, "metadata")["generation"] = 2
			case "grant":
				old()
				condition(app, "Ready")["reason"] = "AwaitingDelegation"
			case "read":
				condition(app, "Ready")["status"] = "Unknown"
				condition(app, "Ready")["reason"] = "SourceReadFailed"
			case "operator down":
				old()
				delete(f.live, operatorDeployment)
			case "artifact":
				delete(f.live[bundleSource], "status")
			case "sync":
				sync["lastAttemptedRevision"] = "older"
			case "stalled", "old stall":
				status := child(f.live[schemaSync], "status")
				status["conditions"] = []any{obj{"type": "Stalled", "status": "True", "observedGeneration": status["observedGeneration"]}}
				if test.name == "old stall" {
					status["lastAttemptedRevision"] = "older"
				}
			case "release retry":
				condition(f.live[operatorRelease], "Ready")["status"] = "False"
			case "schema":
				sync["lastAppliedRevision"] = "older"
				condition(f.live[bundleSync], "Ready")["status"] = "Unknown"
				condition(f.live[schemaSync], "Ready")["status"] = "False"
				condition(f.live[schemaSync], "Ready")["message"] = marker
				delete(f.live[operatorRelease], "status")
			case "digest":
				child(f.live[operatorRelease], "status")["lastAttemptedRevisionDigest"] = "older"
			case "chart":
				child(f.live["OCIRepository/chomage-system/chomage-operator"], "metadata")["generation"] = 2
			case "release namespace":
				child(child(f.live[operatorRelease], "spec"), "values")["workloadNamespace"] = "other"
			case "wrong mode", "wrong namespace":
				pod := child(child(child(f.live[operatorDeployment+"-network"], "spec"), "template"), "spec")
				args := pod["containers"].([]any)[0].(obj)["args"].([]any)
				if test.name == "wrong mode" {
					args[0] = "application"
				} else {
					args[1] = "other"
				}
			case "rollout":
				child(f.live[operatorDeployment+"-network"], "metadata")["generation"] = 2
			case "failure":
				child(f.live[operatorDeployment], "status")["conditions"] = []any{obj{"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded"}}
			case "scheduling":
				delete(f.live[operatorRelease], "status")
				f.pods = []any{obj{"spec": obj{"serviceAccountName": flux.Operator}, "status": obj{"conditions": []any{obj{"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": marker + " Insufficient memory"}}}}}
			}
			slices.Reverse(objects)
			changes, err := k.inspectAll(ctx, objects)
			must(t, err)
			if len(changes) != 0 {
				t.Fatal("took over Flux or operator work")
			}
			live, err := k.readAll(ctx, objects)
			must(t, err)
			state, err := k.verifyObserved(ctx, objects, live)
			must(t, err)
			if !strings.Contains(state.message, test.want) || (test.want == "") != (state.message == "") || strings.Contains(state.message, marker) || len(f.writes) != 0 {
				t.Fatal("wrong or unsafe diagnostic", state)
			}
			pending, err := state.progress()
			if test.stop == "" {
				if err != nil || pending != state.message {
					t.Fatal("unexpected blocker", pending, err)
				}
			} else if err == nil || pending != "" || BlockerCode(err) != string(test.stop) {
				t.Fatal("wrong delivery outcome", test.stop, pending, err)
			}
		})
	}
}

func TestGrantRequiresLiveDelegation(t *testing.T) {
	k, f := fixture(t, "empty", oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	k.config.Cluster.Operator.SelfUpdate = true
	for _, o := range k.desired() {
		f.expected[key(o)] = o
		if !(action{object: o}).grantsSelfUpdate() {
			f.live[key(o)] = serverObject(t, o)
		}
	}
	f.platformChildren(k)
	child(child(f.live["Cluster/chomage-apps/"+k.config.Cluster.Name], "spec"), "operator")["selfUpdate"] = false
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	must(t, k.bindScope())
	if len(changes) != 1 || !changes[0].grantsSelfUpdate() {
		t.Fatal("missing grant plan")
	}
	if err := k.applyChanges(t.Context(), changes, nil, &Result{}); err == nil || BlockerCode(err) != "blocked" || !strings.Contains(err.Error(), "stale Cluster") || len(f.writes) != 0 {
		t.Fatal("granted stale delegation", err)
	}
}
