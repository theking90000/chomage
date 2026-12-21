package delivery

import (
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func workloadFixture(t *testing.T, target, uid string) (*client, *fakeAPI) {
	t.Helper()
	k, f := fixture(t, "empty", oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	k.uids = map[string]string{"Namespace//" + intent.DefaultWorkloads: "present"}
	for name, identity := range map[string]string{intent.WorkloadPrefix + intent.DefaultNamespace: "", target: uid} {
		for _, o := range flux.WorkloadAccess(k.config, name, identity) {
			f.expected[key(o)] = o
		}
	}
	return k, f
}

func TestSharedWorkloadLifecycle(t *testing.T) {
	const target = intent.WorkloadPrefix + "git"
	k, f := workloadFixture(t, target, "")
	k.config.Applications["one"] = intent.Application{Namespace: "git", Package: intent.Package{Registry: "packages", Name: "git"}, Version: "1.0.0"}
	k.config.Applications["two"] = intent.Application{Namespace: "git", Package: intent.Package{Registry: "packages", Name: "git"}, Version: "1.0.0"}
	must(t, k.bindScope())
	plan := func() permissionPlan {
		t.Helper()
		var p permissionPlan
		must(t, k.planPermissions(t.Context(), &p))
		return p
	}
	initial := plan()
	if len(initial.apply) != 8 || len(f.writes) != 0 {
		t.Fatal("expected one default and one shared boundary, no writes")
	}
	for _, a := range initial.apply {
		must(t, k.applyOnce(t.Context(), a))
	}
	delete(k.config.Applications, "one")
	if p := plan(); len(p.apply)+len(p.remove)+len(p.pending) != 0 {
		t.Fatal("removing one app changed a shared grant")
	}
	delete(k.config.Applications, "two")
	f.releases = []any{obj{"spec": obj{"serviceAccountName": target}}}
	if p := plan(); len(p.pending) != 1 || len(p.remove) != 0 {
		t.Fatal("withdrew the installer during Helm uninstall")
	}
	f.releases = []any{}
	p := plan()
	if len(p.remove) != 3 || p.remove[0].object.Kind != "ServiceAccount" || p.remove[2].object.Kind != "RoleBinding" {
		t.Fatal("unsafe cleanup order")
	}
	for len(p.remove) > 0 {
		a := p.remove[len(p.remove)-1]
		if a.object.Kind == "Namespace" {
			t.Fatal("removed data namespace")
		}
		delete(f.live, key(a.object))
		next := plan()
		if len(next.remove) != len(p.remove)-1 || len(next.apply) != 0 {
			t.Fatal("cleanup failed to resume")
		}
		p = next
	}
}

func TestIsolatedWorkloadRequiresFreshIdentity(t *testing.T) {
	const old = "11223344-5566-7788-9900-aabbccddeeff"
	const next = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	target := intent.ApplicationNamespace("console")
	k, f := workloadFixture(t, target, old)
	k.config.Applications["console"] = intent.Application{Namespace: intent.IsolatedNamespace}
	plan := func(uid string) permissionPlan {
		t.Helper()
		var p permissionPlan
		must(t, k.planWorkloads(t.Context(), map[string]string{"console": uid}, &p))
		return p
	}
	if p := plan(""); len(p.pending) != 1 || len(p.apply) != 4 {
		t.Fatal("activated isolated client before observing UID")
	}
	for _, a := range plan(old).apply {
		f.live[key(a.object)] = serverObject(t, a.object)
	}
	if p := plan(old); len(p.apply)+len(p.remove) != 0 {
		t.Fatal("changed converged access")
	}
	f.releases = []any{obj{"spec": obj{"targetNamespace": target}}}
	if p := plan(next); len(p.pending) != 1 || len(p.apply)+len(p.remove) != 0 {
		t.Fatal("replaced installer under live release")
	}
	f.releases = []any{}
	f.pods = []any{obj{}}
	if err := k.planWorkloads(t.Context(), map[string]string{"console": next}, &permissionPlan{}); err == nil {
		t.Fatal("enabled a fresh editor identity under a leftover workload")
	}
	f.pods = nil
	if p := plan(next); len(p.remove) != 4 || len(p.apply) != 4 || p.apply[0].object.Metadata.Name != intent.ApplicationAccount(next) {
		t.Fatal("reused old identity")
	}
	delete(f.live, "ServiceAccount/"+intent.DefaultWorkloads+"/"+target)
	if err := k.planWorkloads(t.Context(), map[string]string{"console": old}, &permissionPlan{}); err == nil {
		t.Fatal("recreated identity under standing binding")
	}
}

func TestRetireProvisioner(t *testing.T) {
	k, f := workloadFixture(t, intent.WorkloadPrefix+"git", "")
	deployment := kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator+"-provision", nil)
	f.expected[key(deployment)] = deployment
	f.live[key(deployment)] = serverObject(t, deployment)
	for _, ns := range []string{"", intent.DefaultWorkloads} {
		kind := "Role"
		if ns == "" {
			kind = "ClusterRole"
		}
		binding := kubernetes.Resource(rbac, kind+"Binding", ns, formerProvisioner, obj{
			"subjects": []obj{{"kind": "ServiceAccount", "name": formerProvisioner, "namespace": intent.OperatorNamespace}},
			"roleRef":  obj{"apiGroup": "rbac.authorization.k8s.io", "kind": kind, "name": formerProvisioner},
		})
		f.live[key(binding)] = serverObject(t, flux.Owned(k.config, []kubernetes.Object{binding})[0])
	}
	var p permissionPlan
	must(t, k.planPermissions(t.Context(), &p))
	if len(p.pending) != 1 || len(p.apply)+len(p.remove) != 0 {
		t.Fatal("replaced active provisioner")
	}
	delete(f.live, key(deployment))
	p = permissionPlan{}
	must(t, k.planPermissions(t.Context(), &p))
	if len(p.remove) != 2 || len(p.apply) != 4 {
		t.Fatal("expected to retire both v6 grants and establish the default group")
	}
	grant := f.live[key(p.remove[0].object)]
	delete(child(child(grant, "metadata"), "labels"), flux.OwnerLabel)
	if err := k.planPermissions(t.Context(), &permissionPlan{}); err == nil {
		t.Fatal("removed foreign provisioner grant")
	}
}
