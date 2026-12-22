package delivery

import (
	"context"

	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func workloadInstaller(name string) bool {
	for _, prefix := range []string{intent.WorkloadPrefix, intent.ApplicationPrefix} {
		if id, ok := strings.CutPrefix(name, prefix); ok {
			return intent.Name(id) && len(id) <= 48
		}
	}
	return false
}

const formerProvisioner = "chomage-provisioner"

// v6 delegated cluster-wide provisioning. Withdraw both grants once the
// old Deployment has gone. Never trust a similarly named foreign binding.
func (k client) retireProvisioner(ctx context.Context, grants map[string]kubernetes.Fields, p *permissionPlan) error {
	var obsolete []action
	for _, ns := range []string{intent.DefaultWorkloads, ""} {
		role := "Role"
		if ns == "" {
			role = "ClusterRole"
		}
		o := kubernetes.Resource(rbac, role+"Binding", ns, formerProvisioner, kubernetes.Fields{
			"roleRef":  kubernetes.Fields{"kind": role, "apiGroup": "rbac.authorization.k8s.io", "name": formerProvisioner},
			"subjects": []kubernetes.Fields{{"kind": "ServiceAccount", "namespace": intent.OperatorNamespace, "name": formerProvisioner}},
		})
		got := grants[key(o)]
		if got == nil {
			continue
		}
		o = flux.Owned(k.config, []kubernetes.Object{o})[0]
		if change, err := inspect(o, got); err != nil || change != nil {
			return errRole
		}
		k.uids[key(o)] = field(got, "metadata", "uid")
		obsolete = append(obsolete, *conditional(o, got))
	}
	if len(obsolete) == 0 {
		return nil
	}
	deployment, err := k.get(ctx, kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator+"-provision", nil))
	if err != nil {
		return err
	}
	if deployment != nil {
		p.pending = append(p.pending, "Waiting for the v7 bundle to retire the provisioner before replacing its grants")
		return nil
	}
	p.remove = append(p.remove, obsolete...)
	return nil
}
