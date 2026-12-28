package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/managedfields"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/structured-merge-diff/v6/typed"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

const ownerKey = "chomage.dev/publisher"

// Both sides of the comparison must cover the same inventory-wide kinds.
func publishable(r metav1.APIResource) bool {
	return !r.Namespaced && !strings.Contains(r.Name, "/") &&
		slices.Contains(r.Verbs, "list") && slices.Contains(r.Verbs, "patch")
}

// Apply reconciles one publisher's complete set. A successful empty set
// withdraws every object it owns. Never call Apply with a partial source.
func Apply(ctx context.Context, owner string, objects []unstructured.Unstructured) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if len(validation.IsDNS1123Label(owner)) != 0 {
		return base.Result{}, errors.New("invalid publisher name")
	}
	desired, err := validate(objects)
	if err != nil {
		return base.Result{}, err
	}
	env, ok := base.EnvironmentFrom[resources.Environment](ctx)
	if !ok {
		return base.Result{}, errors.New("missing Resources environment")
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(env.Kubeconfig)
	if err != nil {
		return base.Result{}, errors.New("invalid Resources configuration")
	}
	api, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return base.Result{}, errors.New("cannot open Resources client")
	}
	discover, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return base.Result{}, errors.New("cannot open discovery client")
	}

	// Discover each group/version once per pass so newly installed CRDs are visible.
	kinds := make(map[string]map[string]string)
	var results []base.Result
	var changes []change
	for i := range objects {
		obj := &objects[i]
		version := obj.GetAPIVersion()
		if _, seen := kinds[version]; !seen {
			list, err := discover.ServerResourcesForGroupVersionWithContext(ctx, version)
			if err != nil && !apierrors.IsNotFound(err) {
				return failure(ctx, "discover "+version, err)
			}
			kinds[version] = make(map[string]string)
			if list != nil && err == nil {
				for _, r := range list.APIResources {
					if publishable(r) {
						kinds[version][r.Kind] = r.Name
					}
				}
			}
		}
		plural := kinds[version][obj.GetKind()]
		if plural == "" {
			results = append(results, base.Result{State: base.Blocked, Message: "missing inventory definition for " + obj.GroupVersionKind().String()})
			continue
		}
		gvr := obj.GroupVersionKind().GroupVersion().WithResource(plural)
		c, result, err := plan(ctx, api.Resource(gvr), owner, obj.DeepCopy())
		if err != nil {
			return base.Result{}, err
		}
		if result.State == base.Blocked {
			return result, nil
		}
		if c != nil {
			changes = append(changes, *c)
		}
	}
	for _, c := range changes {
		if _, err := c.apply(ctx, nil); err != nil {
			result, err := failure(ctx, "publish "+c.target, err)
			return compose.Merge(append(results, result)...), err
		}
		results = append(results, base.Result{State: base.Pending, Message: "published " + c.target})
	}
	// A fresh pass must confirm the desired objects before removing old ones.
	if len(results) != 0 {
		return compose.Merge(results...), nil
	}
	meta, err := metadata.NewForConfig(cfg)
	if err != nil {
		return base.Result{}, errors.New("cannot open Resources metadata client")
	}
	return withdraw(ctx, discover, meta, owner, desired)
}

func validate(objects []unstructured.Unstructured) (map[string]bool, error) {
	seen := make(map[string]bool)
	for i := range objects {
		obj := &objects[i]
		gvk := obj.GroupVersionKind()
		if (gvk.Group != "" && len(validation.IsDNS1123Subdomain(gvk.Group)) != 0) ||
			len(validation.IsDNS1035Label(gvk.Version)) != 0 || gvk.GroupVersion().String() != obj.GetAPIVersion() ||
			len(validation.IsCIdentifier(gvk.Kind)) != 0 || len(validation.IsDNS1123Subdomain(obj.GetName())) != 0 {
			return nil, fmt.Errorf("declaration %d needs a valid apiVersion, kind and metadata.name", i+1)
		}
		key := gvk.GroupKind().String() + "/" + obj.GetName()
		if seen[key] {
			return nil, fmt.Errorf("duplicate %s", key)
		}
		seen[key] = true
		if _, exists := obj.Object["status"]; exists {
			return nil, fmt.Errorf("%s cannot declare status", key)
		}
		meta, _, _ := unstructured.NestedMap(obj.Object, "metadata")
		for field := range meta {
			if field != "name" && field != "labels" && field != "annotations" {
				return nil, fmt.Errorf("%s has unsupported metadata", key)
			}
		}
		annotations, _, err := unstructured.NestedStringMap(obj.Object, "metadata", "annotations")
		if _, exists := annotations[ownerKey]; exists || err != nil {
			return nil, fmt.Errorf("%s has invalid or reserved annotations", key)
		}
	}
	return seen, nil
}

// A change carries the resource version observed before the dry run.
type change struct {
	api                   dynamic.ResourceInterface
	name, target, manager string
	patch                 []byte
}

func (c change) apply(ctx context.Context, dryRun []string) (*unstructured.Unstructured, error) {
	force := true
	return c.api.Patch(ctx, c.name, types.ApplyPatchType, c.patch, metav1.PatchOptions{
		FieldManager: c.manager, FieldValidation: metav1.FieldValidationStrict, Force: &force, DryRun: dryRun,
	})
}

func plan(ctx context.Context, api dynamic.ResourceInterface, owner string, want *unstructured.Unstructured) (*change, base.Result, error) {
	name := want.GetName()
	target := want.GetKind() + "/" + name
	manager := "chomage-publish-" + owner
	annotations := want.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[ownerKey] = owner
	want.SetAnnotations(annotations)
	live, err := api.Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		want.SetResourceVersion("0")
	case err != nil:
		result, err := failure(ctx, "read "+target, err)
		return nil, result, err
	case live.GetDeletionTimestamp() != nil || live.GetAnnotations()[ownerKey] != owner || live.GetResourceVersion() == "":
		return nil, base.Result{State: base.Blocked, Message: target + " is terminating or ownership cannot be confirmed"}, nil
	default:
		// Avoid a dry run on unchanged declarations, even with API defaults.
		var owned unstructured.Unstructured
		if managedfields.ExtractInto(live, typed.DeducedParseableType, manager, &owned, "") == nil {
			owned.SetName(name)
			if reflect.DeepEqual(owned.Object, want.Object) {
				return nil, base.Result{State: base.Converged}, nil
			}
		}
		want.SetResourceVersion(live.GetResourceVersion())
	}
	patch, err := json.Marshal(want.Object)
	if err != nil {
		return nil, base.Result{}, errors.New("cannot encode " + target)
	}
	c := &change{api: api, name: name, target: target, manager: manager, patch: patch}
	// The API knows the defaults, validation rules and merge strategy for each kind.
	preview, err := c.apply(ctx, []string{metav1.DryRunAll})
	if err != nil {
		result, err := failure(ctx, "validate "+target, err)
		return nil, result, err
	}
	if live != nil {
		preview.SetManagedFields(nil)
		live.SetManagedFields(nil)
		if reflect.DeepEqual(preview.Object, live.Object) {
			return nil, base.Result{State: base.Converged}, nil
		}
	}
	return c, base.Result{}, nil
}

// API errors can echo the contents of a declaration.
func failure(ctx context.Context, operation string, err error) (base.Result, error) {
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	msg := fmt.Sprintf("%s: %s", operation, apierrors.ReasonForError(err))
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsConflict(err) ||
		apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) || apierrors.IsNotFound(err) {
		return base.Result{State: base.Blocked, Message: msg}, nil
	}
	return base.Result{}, errors.New(msg)
}
