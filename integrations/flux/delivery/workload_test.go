package delivery

import (
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestRetireProvisioner(t *testing.T) {
	k, f := fixture(t, "empty", false)
	k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]coreapi.Application{coreapi.PlatformName: testPlatform()}
	k.uids = map[string]string{}
	deployment := kubernetes.Resource("apps/v1", "Deployment", coreapi.OperatorNamespace, flux.Operator+"-provision", nil)
	f.expected[key(deployment)] = deployment
	f.live[key(deployment)] = serverObject(t, deployment)
	for _, ns := range []string{"", coreapi.DefaultWorkloads} {
		kind := "Role"
		if ns == "" {
			kind = "ClusterRole"
		}
		binding := kubernetes.Resource(rbac, kind+"Binding", ns, formerProvisioner, obj{
			"subjects": []obj{{"kind": "ServiceAccount", "name": formerProvisioner, "namespace": coreapi.OperatorNamespace}},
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
	if len(p.remove) != 2 || len(p.apply) != 0 {
		t.Fatal("expected to retire both v6 grants without provisioning workloads")
	}
	grant := f.live[key(p.remove[0].object)]
	delete(child(child(grant, "metadata"), "labels"), flux.OwnerLabel)
	if err := k.planPermissions(t.Context(), &permissionPlan{}); err == nil {
		t.Fatal("removed foreign provisioner grant")
	}
}
