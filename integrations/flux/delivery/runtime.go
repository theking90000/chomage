package delivery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
	strict "sigs.k8s.io/json"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/flux/release"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	runtimeRules = "chomage.dev/runtime-rules"
	runtimePin   = "chomage.dev/runtime-digest"
	runtimeSpec  = "chomage.dev/release-spec"
)

var errRuntimeRules = errors.New("expected explicit get, list or watch rules on declaration resources other than Keys, without subresources or wildcards")
var errRuntimeTarget = errors.New("runtime read requires a verified, established declaration API")

// Accept native PolicyRule JSON, never manifests or subjects. RBAC alone
// cannot constrain a patch to a finalizer or a write to an owned child.
func readRules(raw string, selected *catalog.Catalog) ([]rbacv1.PolicyRule, error) {
	if len(raw) > 16384 {
		return nil, errRuntimeRules
	}
	var rules []rbacv1.PolicyRule
	problems, err := strict.UnmarshalStrict([]byte(raw), &rules)
	if err != nil || len(problems) > 0 || rules == nil || len(rules) > 32 {
		return nil, errRuntimeRules
	}
	for _, r := range rules {
		if len(r.APIGroups) != 1 || len(r.Resources) == 0 || len(r.Verbs) == 0 || r.NonResourceURLs != nil || r.ResourceNames != nil && len(r.ResourceNames) == 0 {
			return nil, errRuntimeRules
		}
		for _, verb := range r.Verbs {
			if verb != "get" && verb != "list" && verb != "watch" {
				return nil, errRuntimeRules
			}
		}
		for _, name := range r.ResourceNames {
			if len(validation.IsDNS1123Subdomain(name)) != 0 {
				return nil, errRuntimeRules
			}
		}
		group := r.APIGroups[0]
		for _, resource := range r.Resources {
			if group == coreapi.Group && resource == "keys" || len(validation.IsDNS1123Label(resource)) != 0 {
				return nil, errRuntimeRules
			}
			if !slices.Contains(selected.GroupResources(group), resource) {
				if catalog.ExternalGroup(group) {
					return nil, errRuntimeTarget
				}
				return nil, errRuntimeRules
			}
		}
	}
	return rules, nil
}

func (k client) requestedRules(ctx context.Context, raw string) ([]rbacv1.PolicyRule, error) {
	rules, err := readRules(raw, distribution.Catalog())
	if !errors.Is(err, errRuntimeTarget) {
		return rules, err
	}
	// A local schema cannot expand the target set. Check the live provider,
	// Flux inventory and established definition again before binding.
	selected, err := k.permissionCatalog(ctx)
	if err != nil || selected == nil {
		return nil, errors.New("cannot verify the live provider inventory for runtime reads")
	}
	return readRules(raw, selected)
}

type runtimeGrant struct {
	name, uid, digest, spec string
	rules                   []rbacv1.PolicyRule
}

func (g runtimeGrant) describe() string {
	rules, _ := json.Marshal(g.rules)
	return fmt.Sprintf("Application/%s at %s, release spec %s, ServiceAccount %s/%s in %s, rules %s", g.name, g.digest, g.spec, coreapi.ApplicationNamespace(g.name), coreapi.ApplicationAccount(g.uid), coreapi.DefaultWorkloads, rules)
}

func (g runtimeGrant) objects(c instance.Config) []kubernetes.Object {
	id := flux.RuntimeGrantPrefix + g.name
	objects := []kubernetes.Object{
		kubernetes.Resource(rbac, "Role", coreapi.DefaultWorkloads, id, kubernetes.Fields{"rules": g.rules}),
		kubernetes.Resource(rbac, "RoleBinding", coreapi.DefaultWorkloads, id, kubernetes.Fields{
			"roleRef":  userRoleRef("Role", id),
			"subjects": []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: coreapi.ApplicationNamespace(g.name), Name: coreapi.ApplicationAccount(g.uid)}},
		}),
	}
	for i := range objects {
		objects[i].Metadata.Labels = map[string]string{flux.RuntimeLabel: "true", coreapi.ApplicationUIDLabel: g.uid}
		objects[i].Metadata.Annotations = map[string]string{runtimePin: g.digest, runtimeSpec: g.spec}
	}
	return flux.Owned(c, objects)
}

// Verify the original subject and all ownership fields even for revocation.
// An interrupted creation can leave a Role without a binding or vice versa.
func (k client) previousGrant(name string, live map[string]kubernetes.Fields) (runtimeGrant, []action, error) {
	g := runtimeGrant{name: name}
	var undo []action
	for i, o := range g.objects(k.config) {
		got := live[key(o)]
		k.uids[key(o)] = field(got, "metadata", "uid")
		if got == nil {
			continue
		}
		if len(undo) == 0 {
			g.uid = field(got, "metadata", "labels", coreapi.ApplicationUIDLabel)
			g.digest = field(got, "metadata", "annotations", runtimePin)
			g.spec = field(got, "metadata", "annotations", runtimeSpec)
			if !coreapi.UUID(g.uid) || !coreapi.Digest(g.digest) || !coreapi.Digest(g.spec) {
				return g, nil, errRole
			}
		}
		if o.Kind == "Role" {
			raw, err := json.Marshal(got["rules"])
			if err != nil || json.Unmarshal(raw, &g.rules) != nil || len(g.rules) == 0 {
				return g, nil, errRole
			}
		}
		previous := g.objects(k.config)[i]
		if change, err := inspect(previous, got); err != nil || change != nil {
			return g, nil, errRole
		}
		undo = append(undo, *conditional(previous, got))
	}
	return g, undo, nil
}

func (k client) chartAnnotations(ctx context.Context, name string) (map[string]string, error) {
	pin := k.config.Applications[name]
	r := k.config.Registries[pin.Package.Registry]
	// Do not contact a new source with a pull credential until bootstrap
	// has verified its approval for this revision.
	approval := kubernetes.Resource("v1", "ConfigMap", coreapi.DefaultWorkloads, coreapi.RegistryApprovals, nil)
	live, err := k.stable(ctx, approval)
	if err != nil {
		return nil, err
	}
	data := map[string]string{}
	for key, v := range child(live, "data") {
		value, ok := v.(string)
		if !ok {
			return nil, errRole
		}
		data[key] = value
	}
	if !coreapi.ApprovedRegistry(data, pin.Package.Registry, r) || field(live, "metadata", "labels", flux.OwnerLabel) != flux.Owner || field(live, "metadata", "labels", flux.InstanceLabel) != k.config.Cluster.Trust.SystemUID {
		return nil, errPendingRegistry
	}
	if annotations, ok := k.charts[name]; ok {
		return annotations, nil
	}
	annotations, files, err := release.ChartRequests(ctx, r, pin, k.registryAuth[r.Credential])
	if err == nil && k.charts != nil {
		k.charts[name] = annotations
		if len(files) > 0 && k.upstream != nil {
			k.upstream[name] = files
		}
	}
	return annotations, err
}

func (k client) releaseIdentity(ctx context.Context, name string) (runtimeGrant, error) {
	g := runtimeGrant{name: name}
	pin := k.config.Applications[name]
	app, err := k.get(ctx, kubernetes.Resource(distribution.APIVersion("Application"), "Application", coreapi.DefaultWorkloads, name, nil))
	if err != nil {
		return g, err
	}
	if app == nil {
		return g, nil
	}
	if !source.SyncedBy(app, flux.Binding, coreapi.DefaultSync) {
		return g, errRole
	}
	if !source.SameApplication(pin, source.Application(app)) {
		return g, nil
	}
	return k.selectedRelease(name, field(app, "metadata", "uid"))
}

func (k client) selectedRelease(name, uid string) (runtimeGrant, error) {
	pin := k.config.Applications[name]
	g := runtimeGrant{name: name, uid: uid, digest: pin.Digest}
	r := k.config.Registries[pin.Package.Registry]
	path, ok := r.Path(pin.Package)
	if !ok || !coreapi.Digest(pin.Digest) || pin.Namespace != coreapi.IsolatedNamespace || !coreapi.UUID(uid) {
		return g, errRole
	}
	spec, err := json.Marshal(definitions.ReleaseSpec(name, g.uid, pin, r, path))
	if err != nil {
		return g, errRole
	}
	g.spec = fmt.Sprintf("sha256:%x", sha256.Sum256(spec))
	return g, nil
}

// A Ready condition on a different HelmRelease or on its previous generation
// cannot establish the package currently using this UID's runtime account.
func (k client) runtimeReady(ctx context.Context, g runtimeGrant) (bool, error) {
	objects := []kubernetes.Object{
		kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", coreapi.DefaultWorkloads, g.name, nil),
		kubernetes.Resource("v1", "ServiceAccount", coreapi.ApplicationNamespace(g.name), coreapi.ApplicationAccount(g.uid), nil),
	}
	live, err := k.readAll(ctx, objects)
	if err != nil {
		return false, err
	}
	hr, account := live[0], live[1]
	if hr == nil || account == nil {
		return false, nil
	}
	labels := child(child(account, "metadata"), "labels")
	if child(account, "metadata")["ownerReferences"] != nil || child(account, "metadata")["finalizers"] != nil || account["imagePullSecrets"] != nil || account["secrets"] != nil || labels[flux.OwnerLabel] != coreapi.WorkloadOwner || labels[flux.InstanceLabel] != k.config.Cluster.Trust.SystemUID || labels[coreapi.ApplicationUIDLabel] != g.uid || account["automountServiceAccountToken"] != false {
		return false, errRole
	}
	refs, _ := child(hr, "metadata")["ownerReferences"].([]any)
	if len(refs) != 1 || !reflect.DeepEqual(refs[0], kubernetes.Fields{"apiVersion": distribution.APIVersion("Application"), "kind": "Application", "controller": true, "uid": g.uid, "name": g.name}) {
		return false, errRole
	}
	raw, err := json.Marshal(hr["spec"])
	return err == nil && fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) == g.spec && field(hr, "status", "lastAttemptedRevisionDigest") == g.digest && source.Health(hr) == source.Ready, nil
}

func (k client) planRuntimeAccess(ctx context.Context, live map[string]kubernetes.Fields, p *permissionPlan, withdrawalsOnly bool) error {
	names := map[string]bool{}
	for name, a := range k.config.Applications {
		if !withdrawalsOnly && a.Namespace == coreapi.IsolatedNamespace && a.Digest != "" {
			names[name] = true
		}
	}
	for _, o := range live {
		if name, ok := strings.CutPrefix(field(o, "metadata", "name"), flux.RuntimeGrantPrefix); ok {
			if !coreapi.ApplicationName(name) || name == coreapi.PlatformName {
				return errRole
			}
			names[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if err := k.planRuntimeGrant(ctx, name, live, p, withdrawalsOnly); err != nil {
			return fmt.Errorf("Application/%s runtime access, %w", name, err)
		}
	}
	return nil
}

func (k client) planRuntimeGrant(ctx context.Context, name string, live map[string]kubernetes.Fields, p *permissionPlan, withdrawalsOnly bool) error {
	old, undo, err := k.previousGrant(name, live)
	if err != nil {
		return err
	}
	withdraw := func() {
		if len(undo) > 0 {
			p.remove = append(p.remove, undo...)
			p.runtimeChanges = append(p.runtimeChanges, "withdraw "+old.describe())
		}
	}
	pin := k.config.Applications[name]
	if pin.Namespace != coreapi.IsolatedNamespace || pin.Digest == "" {
		withdraw()
		return nil
	}
	// The new pin or values alone can make a previous approval obsolete,
	// even while the Registry is unavailable or Flux waits for a new API.
	if len(undo) > 0 {
		desired, err := k.selectedRelease(name, old.uid)
		if err != nil {
			return err
		}
		if desired.digest != old.digest || desired.spec != old.spec || len(old.rules) == 0 {
			withdraw()
			p.pending = append(p.pending, "Run chomage after Helm reconciles the new release for Application/"+name)
			return nil
		}
	}
	g, err := k.releaseIdentity(ctx, name)
	if err != nil {
		return err
	}
	if len(undo) > 0 {
		// A deleted release cannot be recreated while its Role is still a
		// policy parameter. Distinguish a confirmed absence from a failed read.
		hr, err := k.get(ctx, kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", coreapi.DefaultWorkloads, name, nil))
		if err != nil {
			return err
		}
		if hr == nil || g.uid != "" && g.uid != old.uid {
			withdraw()
			p.pending = append(p.pending, "Run chomage after Helm reconciles the replacement for Application/"+name)
			return nil
		}
		// Approval for a retained API ends with its verified provider. Only a
		// complete inventory can prove that the target has disappeared.
		original, _ := json.Marshal(old.rules)
		if _, err := k.requestedRules(ctx, string(original)); err != nil {
			if errors.Is(err, errRuntimeTarget) {
				withdraw()
			}
			p.pending = append(p.pending, fmt.Sprintf("Application/%s runtime access, %v", name, err))
			return nil
		}
	}
	if withdrawalsOnly {
		return nil
	}
	annotations, err := k.chartAnnotations(ctx, name)
	if errors.Is(err, errPendingRegistry) {
		p.pending = append(p.pending, "Verify Registry approval before inspecting Application/"+name)
		return nil
	}
	if err != nil {
		p.pending = append(p.pending, "Cannot verify pinned chart metadata for Application/"+name+", check its Registry and digest")
		return ctx.Err()
	}
	raw, ok := annotations[runtimeRules]
	if !ok {
		withdraw()
		return nil
	}
	rules, err := k.requestedRules(ctx, raw)
	if err != nil {
		p.pending = append(p.pending, fmt.Sprintf("Application/%s runtime access withheld, %v", name, err))
		return nil
	}
	if len(rules) == 0 {
		withdraw()
		return nil
	}
	if g.uid == "" {
		p.pending = append(p.pending, "Waiting for Flux to apply Application/"+name+" before granting runtime access")
		return nil
	}
	g.rules = rules
	if len(undo) > 0 && !reflect.DeepEqual(g, old) {
		withdraw()
		p.pending = append(p.pending, "Run chomage after the previous runtime grant is withdrawn for Application/"+name)
		return nil
	}
	ready, err := k.runtimeReady(ctx, g)
	if err != nil {
		return err
	}
	if !ready {
		p.pending = append(p.pending, "Waiting for the pinned HelmRelease and runtime account for Application/"+name)
		return nil
	}
	if len(undo) == 2 {
		return nil
	}
	path, _ := k.config.Registries[pin.Package.Registry].Path(pin.Package)
	p.runtimeChanges = append(p.runtimeChanges, "grant "+g.describe()+" for oci://"+path)
	p.grants = append(p.grants, g)
	for _, o := range g.objects(k.config) {
		if live[key(o)] == nil {
			p.apply = append(p.apply, action{object: o, create: true})
		}
	}
	return nil
}

// Admission registration and parameter watches are asynchronous. A Role
// with no binding grants nothing until the release guard rejects a change.
func (k client) checkRuntimeGrant(ctx context.Context, g runtimeGrant, activate bool) error {
	if err := k.checkSource(ctx); err != nil {
		return err
	}
	annotations, err := k.chartAnnotations(ctx, g.name)
	if err != nil {
		return err
	}
	rules, err := k.requestedRules(ctx, annotations[runtimeRules])
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(rules, g.rules) {
		return errConcurrent
	}
	if activate {
		for _, o := range flux.Owned(k.config, flux.RuntimePolicies(k.config.Cluster.Trust.SystemUID)) {
			live, err := k.stable(ctx, o)
			if err != nil {
				return err
			}
			if change, err := inspect(o, live); err != nil || change != nil {
				return errConcurrent
			}
		}
		path := "/apis/helm.toolkit.fluxcd.io/v2/namespaces/" + coreapi.DefaultWorkloads + "/helmreleases/" + g.name + "?dryRun=All&fieldManager=" + manager
		allow := []byte(`[{"op":"replace","path":"/spec/interval","value":"10m"}]`)
		deny := []byte(`[{"op":"replace","path":"/spec/interval","value":"9m"}]`)
		if err := k.verifyAdmission(ctx, "PATCH", path, allow, deny, apierrors.IsForbidden); err != nil {
			return err
		}
	}
	live, err := k.grantInventory(ctx)
	if err != nil {
		return err
	}
	old, seen, err := k.previousGrant(g.name, live)
	if err != nil {
		return err
	}
	if activate && (len(seen) != 1 || seen[0].object.Kind != "Role" || !reflect.DeepEqual(old, g)) || !activate && len(seen) != 0 {
		return errConcurrent
	}
	want, err := k.releaseIdentity(ctx, g.name)
	if err != nil {
		return err
	}
	if want.uid != g.uid || want.spec != g.spec || want.digest != g.digest {
		return errConcurrent
	}
	ready, err := k.runtimeReady(ctx, g)
	if err != nil {
		return err
	}
	if !ready {
		return errConcurrent
	}
	return k.checkDispatch(ctx)
}

// The ordinary grant pass runs after both syncs. Run its withdrawal checks
// independently when waiting for Flux, before a locked release can stall it.
func (k client) withdrawReplacedRuntime(ctx context.Context, out *Result) error {
	live, err := k.grantInventory(ctx)
	if err != nil {
		return err
	}
	var p permissionPlan
	if err := k.planRuntimeAccess(ctx, live, &p, true); err != nil {
		return err
	}
	if len(p.remove) == 0 {
		return nil
	}
	if err := k.checkSource(ctx); err != nil {
		return err
	}
	for _, a := range slices.Backward(p.remove) {
		if err := k.withdraw(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, "removed "+key(a.object))
	}
	out.Proposed = append(out.Proposed, p.runtimeChanges...)
	out.Pending = "Previous runtime access withdrawn. Run chomage again after Flux reconciles the new release"
	return nil
}
