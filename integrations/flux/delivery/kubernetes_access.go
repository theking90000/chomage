package delivery

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const accessPrefix = "chomage-access-"

func userGrantObject(o kubernetes.Object) bool {
	return (o.Kind == "Role" || o.Kind == "RoleBinding" || o.Kind == "ClusterRoleBinding") && strings.HasPrefix(o.Metadata.Name, accessPrefix)
}

func validUserSubject(s kubernetes.Fields) bool {
	uid, ok := strings.CutPrefix(field(s, "name"), coreapi.KubernetesUser(""))
	return ok && coreapi.UUID(uid) && len(s) == 3 && s["kind"] == "User" && s["apiGroup"] == rbacv1.GroupName
}

func accessDeclaration(c instance.Config, name string) kubernetes.Object {
	return kubernetes.Resource(distribution.APIVersion("KubernetesAccess"), "KubernetesAccess", coreapi.DefaultWorkloads, name, kubernetes.Fields{"spec": c.KubernetesAccess[name]})
}

// Trust only the live UID. All rules come from the validated checkout.
func accessUID(o kubernetes.Object, live kubernetes.Fields) (string, error) {
	if live == nil {
		return "", nil
	}
	if !source.SyncedBy(live, flux.Binding, coreapi.DefaultSync) {
		return "", fmt.Errorf("cannot verify Flux ownership of KubernetesAccess %s", o.Metadata.Name)
	}
	want, err := declared(o)
	if err != nil {
		return "", err
	}
	if !reflect.DeepEqual(live["spec"], want["spec"]) {
		return "", nil
	}
	return field(live, "metadata", "uid"), nil
}

func (k client) planKubernetesAccess(ctx context.Context, live map[string]kubernetes.Fields, p *permissionPlan) error {
	names := map[string]bool{}
	var objects []kubernetes.Object
	for name, a := range k.config.KubernetesAccess {
		if err := a.Validate(name); err != nil {
			return err
		}
		names[name] = true
		objects = append(objects, accessDeclaration(k.config, name))
	}
	for _, item := range live {
		if name, ok := strings.CutPrefix(field(item, "metadata", "name"), accessPrefix); ok {
			names[name] = true
		}
	}
	uids := map[string]string{}
	if len(objects) > 0 && k.uids["Namespace//"+coreapi.DefaultWorkloads] != "" {
		current, err := k.readAll(ctx, objects)
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		for i, item := range current {
			uid, err := accessUID(objects[i], item)
			if err != nil {
				return err
			}
			uids[objects[i].Metadata.Name] = uid
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if _, active := k.config.KubernetesAccess[name]; active && uids[name] == "" {
			p.pending = append(p.pending, "Run chomage after Flux applies KubernetesAccess/"+name)
			continue
		}
		if err := k.planUser(name, uids[name], live, p); err != nil {
			return err
		}
	}
	return nil
}

func userRoleRef(kind, name string) rbacv1.RoleRef {
	return rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: kind, Name: name}
}

// Combine rules in each namespace. Include namespaces that only have an
// orphaned Role or binding so interruptions and scope reductions converge.
func (k client) planUser(name, uid string, live map[string]kubernetes.Fields, p *permissionPlan) error {
	id := accessPrefix + name
	grant := k.config.KubernetesAccess[name]
	subjects := []rbacv1.Subject{{Kind: "User", APIGroup: rbacv1.GroupName, Name: coreapi.KubernetesUser(uid)}}
	binding := kubernetes.Resource(rbac, "ClusterRoleBinding", "", id, kubernetes.Fields{
		"roleRef": userRoleRef("ClusterRole", grant.ClusterRole), "subjects": subjects,
	})
	if grant.ClusterRole != "" || live[key(binding)] != nil {
		if err := k.planGrantObjects(flux.Owned(k.config, []kubernetes.Object{binding}), grant.ClusterRole != "", false, live, p); err != nil {
			return fmt.Errorf("cannot verify owned KubernetesAccess %s cluster binding", name)
		}
	}
	rules := map[string][]rbacv1.PolicyRule{}
	for _, item := range live {
		if item["kind"] != "ClusterRoleBinding" && field(item, "metadata", "name") == id {
			rules[field(item, "metadata", "namespace")] = nil
		}
	}
	for _, rule := range grant.Rules {
		for _, ns := range rule.Namespaces {
			rules[ns] = append(rules[ns], rbacv1.PolicyRule{APIGroups: rule.APIGroups, Resources: rule.Resources, Verbs: rule.Verbs})
		}
	}
	for _, ns := range slices.Sorted(maps.Keys(rules)) {
		objects := flux.Owned(k.config, []kubernetes.Object{
			kubernetes.Resource(rbac, "Role", ns, id, kubernetes.Fields{"rules": rules[ns]}),
			kubernetes.Resource(rbac, "RoleBinding", ns, id, kubernetes.Fields{
				"roleRef":  userRoleRef("Role", id),
				"subjects": subjects,
			}),
		})
		if err := k.planGrantObjects(objects, len(rules[ns]) > 0, false, live, p); err != nil {
			return fmt.Errorf("cannot verify owned KubernetesAccess %s grant in namespace %s", name, ns)
		}
	}
	return nil
}

// VerifyKubernetesAccess is read-only. Reuse the bootstrap comparison before
// issuing a client, including checks for obsolete grants in other namespaces.
func VerifyKubernetesAccess(ctx context.Context, c instance.Config, name string, api *observe.Kubernetes) (string, error) {
	k := client{config: c, uids: map[string]string{}, request: func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		return api.Request(ctx, method, path, body, 4<<20)
	}}
	return k.verifyUser(ctx, name)
}

func (k client) verifyUser(ctx context.Context, name string) (string, error) {
	if err := k.config.KubernetesAccess[name].Validate(name); err != nil {
		return "", err
	}
	system, err := k.get(ctx, kubernetes.Resource("v1", "Namespace", "", "kube-system", nil))
	if err != nil || system == nil {
		return "", errors.New("cannot establish the live Kubernetes cluster identity")
	}
	k.config.Cluster.Trust.SystemUID = field(system, "metadata", "uid")
	o := accessDeclaration(k.config, name)
	current, err := k.get(ctx, o)
	if err != nil {
		return "", err
	}
	uid, err := accessUID(o, current)
	if err != nil || uid == "" {
		return "", fmt.Errorf("KubernetesAccess %s is missing or differs from the checkout, check Flux and run chomage", name)
	}
	live, err := k.grantInventory(ctx)
	if err != nil {
		return "", err
	}
	if err := k.confirmUser(name, uid, live); err != nil {
		return "", err
	}
	return uid, nil
}

// Verification and export both require current, exclusive ownership and
// the complete set of grants, including any that should have been removed.
func (k client) confirmUser(name, uid string, live map[string]kubernetes.Fields) error {
	var p permissionPlan
	if err := k.planUser(name, uid, live, &p); err != nil {
		return err
	}
	if len(p.apply)+len(p.remove) > 0 {
		return fmt.Errorf("KubernetesAccess %s is not reconciled, run chomage before export", name)
	}
	return nil
}
