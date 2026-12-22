package delivery

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/distribution"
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
	cluster := live(distribution.APIVersion("Cluster"), "Cluster", coreapi.DefaultWorkloads, k.config.Cluster.Name, obj{"operator": obj{"selfUpdate": k.config.Cluster.Operator.SelfUpdate}})
	labels(cluster, flux.Binding, coreapi.DefaultSync)
	want := k.config.Applications[coreapi.PlatformName]
	app := live(distribution.APIVersion("Application"), "Application", coreapi.DefaultWorkloads, coreapi.PlatformName, obj{"package": obj{"registry": want.Package.Registry, "name": want.Package.Name}, "version": want.Version, "digest": want.Digest})
	labels(app, flux.Binding, coreapi.DefaultSync)
	ready(app, "Reconciled")

	pin := "sha256:" + strings.Repeat("b", 64)
	for _, component := range flux.PlatformComponents() {
		space, name, installer := component.Namespace, component.Name, component.Installer
		registry := k.config.PullRegistry()
		source := obj{"url": "oci://" + registry.Repository + "/charts/" + component.Chart, "ref": obj{"digest": pin}}
		if registry.Credential != "" {
			source["secretRef"] = obj{"name": flux.RegistrySecret}
		}
		hr := live("helm.toolkit.fluxcd.io/v2", "HelmRelease", space, name, obj{
			"releaseName": name, "serviceAccountName": installer,
			"chart":   obj{"kind": "OCIRepository", "spec": source},
			"install": obj{"crds": "Skip"}, "upgrade": obj{"crds": "Skip"},
		})
		labels(hr, coreapi.PlatformSource, coreapi.PlatformNamespace)
		ready(hr, "Succeeded")
		child(hr, "status")["lastAttemptedRevisionDigest"] = pin
		repo := registry.Repository + "/images/" + component.Image
		values := obj{"image": obj{"repository": repo, "digest": pin}}
		container := obj{"name": component.Chart, "image": repo + "@" + pin}
		if name == flux.Editor {
			values["binding"] = coreapi.DefaultSync + "/" + flux.Binding
		}
		if component.Chart == coreapi.OperatorPackage {
			values["workloadNamespace"] = coreapi.DefaultWorkloads
			container["args"] = []any{coreapi.DefaultWorkloads}
		}
		child(hr, "spec")["values"] = values
		deploy := live("apps/v1", "Deployment", space, name, obj{"replicas": 1, "template": obj{"spec": obj{"serviceAccountName": name, "containers": []any{container}}}})
		deploy["status"] = obj{"observedGeneration": 1, "replicas": 1, "readyReplicas": 1, "updatedReplicas": 1, "availableReplicas": 1}
	}
}

func TestApplicationHealth(t *testing.T) {
	k, f := fixture(t, "empty", false)
	k.config.Applications = map[string]coreapi.Application{
		coreapi.PlatformName: testPlatform(),
	}
	for _, name := range []string{"ready", "failed", "stale", "changed", "blocked", "deploying"} {
		k.config.Applications[name] = coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "http"}, Version: "1.0.0", Values: obj{"count": 2}}
		o := kubernetes.Resource(distribution.APIVersion("Application"), "Application", "chomage-apps", name, obj{
			"spec":   obj{"package": obj{"registry": "packages", "name": "http"}, "version": "1.0.0", "values": obj{"count": 2}},
			"status": obj{"observedGeneration": 1, "conditions": []any{obj{"type": "Ready", "status": "True", "reason": "ReleaseReady", "observedGeneration": 1}}},
		})
		o.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": "chomage-sync"}
		f.expected[key(o)], f.live[key(o)] = o, serverObject(t, o)
		child(f.live[key(o)], "metadata")["generation"] = 1
	}
	for _, tc := range []struct{ name, status, reason string }{
		{"failed", "False", "ReleaseNotReady"},
		{"deploying", "Unknown", "WaitingForHelm"},
		{"blocked", "False", "RegistryUnapproved"},
	} {
		c := condition(f.live["Application/chomage-apps/"+tc.name], "Ready")
		c["status"], c["reason"], c["message"] = tc.status, tc.reason, "untrusted diagnostic"
	}
	child(f.live["Application/chomage-apps/stale"], "metadata")["generation"] = 2
	child(f.live["Application/chomage-apps/changed"], "spec")["version"] = "2.0.0"
	got := k.applicationHealth(t.Context())
	if got == nil || got.Ready != 1 || got.Failed != 1 || got.Unknown != 2 || got.Progressing != 1 || got.Blocked != 1 || len(got.Details) != 5 || len(f.writes) > 0 {
		t.Fatal("incorrect Application snapshot", got)
	}
	for i, name := range []string{"blocked", "changed", "deploying", "failed", "stale"} {
		d := got.Details[i]
		if d.Name != name || d.Reason == "" || d.Message == "" || strings.Contains(d.Message, "untrusted") {
			t.Fatal("incorrect Application detail", d)
		}
	}
	if d := got.Details[0]; d.State != "Blocked" || d.Reason != "RegistryUnapproved" || !strings.Contains(d.Message, "Registry/packages") {
		t.Fatal("missing registry diagnosis", d)
	}
}

func TestPlatformDiagnostics(t *testing.T) {
	for _, test := range []struct {
		name, want string
		stop       stopCode
	}{
		{"healthy", "", ""}, {"recovered", "observe the platform rollout", ""}, {"editor", "Deployment/chomage-editor", blocked}, {"fetch", "GitRepository", ""}, {"apply", "instance Kustomization", ""},
		{"declaration", "Application/chomage", ""}, {"cluster", "stale Cluster", blocked},
		{"updater", "Deployment/chomage-updater", blocked}, {"permission", "Deployment/chomage-permission", blocked}, {"foreign namespace", "chart for HelmRelease", blocked}, {"foreign storage", "chart for HelmRelease", blocked},
		{"suspended source", "chart for HelmRelease", blocked}, {"suspended release", "HelmRelease/chomage-operator", blocked},
		{"alternate source", "chart for HelmRelease", blocked}, {"wrong chart", "chart for HelmRelease", blocked},
		{"wrong secret", "chart for HelmRelease", blocked}, {"wrong layer", "chart for HelmRelease", blocked},
		{"observation", "operator to observe", ""}, {"grant", "delegation unavailable", ""},
		{"operator down", "operator unavailable", blocked}, {"artifact", "Chomage OCI artifact", ""},
		{"sync", "platform Kustomization", ""}, {"schema", "retry CRD Kustomization", ""},
		{"stalled", "CRD Kustomization at the selected bundle revision stalled", failed},
		{"old stall", "waiting for CRD Kustomization", ""}, {"release retry", "retry HelmRelease/chomage-operator", ""},
		{"digest", "HelmRelease/chomage-operator", ""}, {"chart", "chart for HelmRelease", blocked}, {"wrong controller image", "HelmRelease/chomage-access", blocked},
		{"extra argument", "unexpected controller", blocked}, {"wrong namespace", "unexpected controller", blocked},
		{"release namespace", "unexpected workload namespace", blocked},
		{"rollout", "Deployment/chomage-network", ""}, {"failure", "rollout failed", failed},
		{"scheduling", "insufficient schedulable memory", blocked}, {"read", "could not confirm", unknown},
	} {
		if test.name == "updater" && !distribution.Includes("updater") ||
			(test.name == "editor" || test.name == "permission") && !distribution.Includes("editor") {
			continue
		}
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			k, f := fixture(t, "empty", false)
			k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
			k.config.Applications = map[string]coreapi.Application{coreapi.PlatformName: testPlatform()}
			k.config.Cluster.Operator.SelfUpdate = true
			objects := k.desired()
			for _, o := range objects {
				f.expected[key(o)] = o
				f.live[key(o)] = serverObject(t, o)
			}
			f.platformChildren(k)
			sync := child(f.live[bundleSync], "status")
			app := f.live[platformApp]
			chartSpec := child(child(child(f.live[operatorRelease], "spec"), "chart"), "spec")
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
			case "wrong controller image":
				spec := child(f.live["HelmRelease/chomage-system/chomage-access"], "spec")
				child(child(spec, "values"), "image")["repository"] = k.config.PullRegistry().Repository + "/images/network"
			case "permission":
				delete(f.live, "Deployment/chomage-system/chomage-permission")
			case "updater":
				delete(f.live, "Deployment/chomage-updater/chomage-updater")
			case "foreign storage":
				child(f.live[operatorRelease], "spec")["storageNamespace"] = coreapi.DefaultSync
			case "foreign namespace":
				child(f.live[operatorRelease], "spec")["targetNamespace"] = "unrelated"
			case "suspended source":
				chartSpec["suspend"] = true
			case "suspended release":
				child(f.live[operatorRelease], "spec")["suspend"] = true
			case "alternate source":
				child(f.live[operatorRelease], "spec")["chartRef"] = obj{"kind": "OCIRepository", "name": "foreign"}
			case "wrong chart":
				chartSpec["url"] = "oci://registry.example.org/charts/other"
			case "wrong secret":
				chartSpec["secretRef"] = obj{"name": "other"}
			case "wrong layer":
				chartSpec["layerSelector"] = obj{"mediaType": "text/plain"}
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
				child(chartSpec, "ref")["digest"] = "invalid"
			case "release namespace":
				child(child(f.live[operatorRelease], "spec"), "values")["workloadNamespace"] = "other"
			case "extra argument", "wrong namespace":
				pod := child(child(child(f.live["Deployment/chomage-system/chomage-network"], "spec"), "template"), "spec")
				args := pod["containers"].([]any)[0].(obj)["args"].([]any)
				if test.name == "extra argument" {
					pod["containers"].([]any)[0].(obj)["args"] = []any{"network", coreapi.DefaultWorkloads}
				} else {
					args[0] = "other"
				}
			case "rollout":
				child(f.live["Deployment/chomage-system/chomage-network"], "metadata")["generation"] = 2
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
	k, f := fixture(t, "empty", false)
	k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]coreapi.Application{coreapi.PlatformName: testPlatform()}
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

func releasePolicies(mode string, targets ...string) map[string]updaterapi.UpdatePolicy {
	return map[string]updaterapi.UpdatePolicy{
		"release": {
			Applications: targets, Track: updaterapi.UpdateTrack{Tag: "main"},
			Mode: mode, Interval: "12h",
		},
	}
}

func TestUpdaterPlatformGrant(t *testing.T) {
	k, _ := fixture(t, "empty", true)
	k.config.Applications[coreapi.PlatformName] = testPlatform()
	automatic := releasePolicies("Automatic", "example", coreapi.PlatformName)
	notify := releasePolicies("Notify", "example", coreapi.PlatformName)
	if !distribution.Includes("updater") {
		k.config.UpdatePolicies = automatic
		if validScope(k.config) {
			t.Fatal("accepted a grant without an updater")
		}
		return
	}
	role := func() kubernetes.Object {
		for _, o := range k.desired() {
			if key(o) == "Role/"+coreapi.DefaultSync+"/"+flux.Updater {
				return o
			}
		}
		t.Fatal("missing updater editor grant")
		return kubernetes.Object{}
	}
	ordinary := role()
	k.config.UpdatePolicies = maps.Clone(automatic)
	platform := role()
	must(t, k.bindScope())
	must(t, k.checkScope())
	for reason, policies := range map[string]map[string]updaterapi.UpdatePolicy{
		"switched to Notify": notify,
		"removed chomage":    releasePolicies("Automatic", "example"),
		"deleted policy":     nil,
	} {
		// Mutate the reviewed map in place to catch accidental aliasing.
		clear(k.config.UpdatePolicies)
		maps.Copy(k.config.UpdatePolicies, policies)
		must(t, k.config.Validate())
		if k.checkScope() == nil || !reflect.DeepEqual(role(), ordinary) {
			t.Fatalf("%s retained a pending or desired platform grant", reason)
		}
	}
	for _, enabled := range []bool{false, true} {
		before, after := platform, ordinary
		k.config.UpdatePolicies = notify
		if enabled {
			before, after = ordinary, platform
			k.config.UpdatePolicies = automatic
		}
		live := serverObject(t, before)
		change, err := compareObject(k.config, after, live)
		if err != nil || change == nil || len(change.patch) != 4 {
			t.Fatal("expected conditional change of updater authority", err)
		}
		rules := change.patch[3]["value"].([]any)
		rendered := string(encode(t, rules))
		if strings.Contains(rendered, "applications.chomage.dev/platform") != enabled || strings.Contains(rendered, "clusters.chomage.dev") {
			t.Fatal("wrong platform delegation")
		}
		if change, err = compareObject(k.config, after, serverObject(t, after)); err != nil || change != nil {
			t.Fatal("grant did not converge", err)
		}
		live["rules"] = append(live["rules"].([]any), obj{"verbs": []any{"*"}})
		if _, err = compareObject(k.config, after, live); err == nil {
			t.Fatal("accepted unrecognized rules")
		}
		// Earlier versions read Cluster through the editor. Recognize that
		// exact grant with or without a simultaneous delegation change.
		for _, old := range []kubernetes.Object{ordinary, platform} {
			live := serverObject(t, old)
			reads := live["rules"].([]any)[0].(obj)
			reads["resources"] = append(reads["resources"].([]any), "clusters.chomage.dev")
			change, err := compareObject(k.config, after, live)
			if err != nil || change == nil || len(change.patch) != 4 ||
				!reflect.DeepEqual(change.patch[2]["value"], live["rules"]) ||
				!reflect.DeepEqual(change.patch[3]["value"], rules) {
				t.Fatal("failed to withdraw Cluster reads conditionally", err)
			}
			reads["resources"] = append(reads["resources"].([]any), "keys.chomage.dev")
			if _, err := compareObject(k.config, after, live); err == nil {
				t.Fatal("accepted extra editor access")
			}
		}
	}
}
