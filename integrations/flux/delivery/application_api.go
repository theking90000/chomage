package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Only the previously approved catalog may explain a changed Role or policy.
// Existing platform grants and the identity of the grantee must still match.
func approvalChange(c intent.Config, o kubernetes.Object, live kubernetes.Fields) *action {
	before := field(live, "metadata", "annotations", flux.APIApproval)
	if before == o.Metadata.Annotations[flux.APIApproval] {
		return nil
	}
	previous, ok := flux.PreviousApproval(c, o.Kind, before)
	if !ok {
		return nil
	}
	if changed, err := inspect(previous, live); err != nil || changed != nil {
		return nil
	}
	change := conditional(o, live)
	if o.Metadata.Annotations == nil {
		change.patch = append(change.patch, kubernetes.Fields{"op": "remove", "path": "/metadata/annotations"})
	} else {
		change.patch = append(change.patch, kubernetes.Fields{"op": "add", "path": "/metadata/annotations", "value": o.Metadata.Annotations})
	}
	if o.Kind == "Role" {
		change.apiGrant = true
		// On withdrawal, keep access until the instance Kustomization has
		// pruned the declarations that depended on it.
		selected := c.Catalog()
		var old map[string][]string
		if before != "" && json.Unmarshal([]byte(before), &old) != nil {
			return nil
		}
		for group, names := range old {
			for _, n := range names {
				if !slices.Contains(selected.GroupResources(group), n) {
					change.prune = true
				}
			}
		}
		change.patch = append(change.patch, kubernetes.Fields{"op": "replace", "path": "/rules", "value": o.Fields["rules"]})
	} else {
		change.patch = append(change.patch, kubernetes.Fields{"op": "replace", "path": "/spec/validations", "value": child(o.Fields, "spec")["validations"]})
	}
	return change
}

// Only the schema of the single stored version may change. Replacing a
// group, kind, scope, conversion strategy or version requires migration.
func compareDefinition(o kubernetes.Object, want, got, live kubernetes.Fields) (*action, error) {
	before, after := child(got, "spec"), child(want, "spec")
	versions, _ := before["versions"].([]any)
	desired, _ := after["versions"].([]any)
	if len(versions) == 1 && len(desired) == 1 {
		actual, _ := versions[0].(kubernetes.Fields)
		target, _ := desired[0].(kubernetes.Fields)
		if actual != nil && actual["name"] == target["name"] && target["schema"] != nil {
			version := maps.Clone(actual)
			version["schema"] = target["schema"]
			cloned := maps.Clone(before)
			cloned["versions"] = []any{version}
			got["spec"] = cloned
			if reflect.DeepEqual(want, got) {
				a := conditional(o, live)
				a.patch = append(a.patch, kubernetes.Fields{"op": "add", "path": "/spec/versions/0/schema", "value": target["schema"]})
				return a, nil
			}
		}
	}
	return nil, fmt.Errorf("Application API %s changed outside its schema, review before migrating", o.Metadata.Name)
}

// A new name in a group must not grant access to another provider's API.
// Check aggregated API servers and all CRDs, including retained definitions.
func (k client) checkAPIGroups(ctx context.Context) error {
	if len(k.config.ApplicationAPIs) == 0 {
		return nil
	}
	groups := map[string]string{}
	for _, d := range k.config.Catalog().ApplicationDefinitions() {
		groups[d.Spec.Group] = d.Application
	}
	const registry = "apiregistration.k8s.io/v1"
	services, err := k.list(ctx, registry, "APIService", "/apis/"+registry+"/apiservices")
	if err != nil {
		return err
	}
	for _, svc := range services {
		if g := field(svc, "spec", "group"); groups[g] != "" && child(svc, "spec")["service"] != nil {
			return fmt.Errorf("Application API group %s is already served by an aggregated API", g)
		}
	}
	// CRD collections can exceed the response bound. A truncated page or
	// expired continuation must fail the whole observation.
	const api = "apiextensions.k8s.io/v1"
	const path = "/apis/" + api + "/customresourcedefinitions?limit=8"
	next := path
	seen := map[string]bool{}
	for {
		b, err := k.call(ctx, "GET", next, nil)
		if err != nil {
			return err
		}
		var page struct {
			APIVersion, Kind string
			Metadata         *struct {
				Continue           string
				RemainingItemCount int
			}
			Items []kubernetes.Fields
		}
		if json.Unmarshal(b, &page) != nil || page.Metadata == nil || page.Kind != "CustomResourceDefinitionList" || page.APIVersion != api || page.Items == nil || page.Metadata.Continue == "" && page.Metadata.RemainingItemCount != 0 {
			return errors.New("incomplete CRD inventory")
		}
		for _, live := range page.Items {
			g := field(live, "spec", "group")
			if g == "" {
				return errors.New("unknown CRD group")
			}
			owner := groups[g]
			if owner == "" {
				continue
			}
			// As in readAll, typed lists may omit item type metadata.
			if _, present := live["apiVersion"]; !present {
				live["apiVersion"] = api
			}
			for _, label := range []string{flux.InstanceLabel, flux.OwnerLabel, intent.ApplicationLabel} {
				if !owned(live, "metadata", "labels", label) {
					return fmt.Errorf("unverified owner of Application API group %s", g)
				}
			}
			labels := child(child(live, "metadata"), "labels")
			if labels[flux.InstanceLabel] != k.config.Cluster.Trust.SystemUID || labels[flux.OwnerLabel] != flux.Owner || labels[intent.ApplicationLabel] != owner || child(live, "metadata")["deletionTimestamp"] != nil {
				return fmt.Errorf("Application API group %s has a foreign or terminating CRD", g)
			}
		}
		if page.Metadata.Continue == "" {
			return nil
		}
		if seen[page.Metadata.Continue] {
			return errors.New("invalid CRD pagination")
		}
		seen[page.Metadata.Continue] = true
		next = path + "&continue=" + url.QueryEscape(page.Metadata.Continue)
	}
}

// Before granting access, verify readiness and the same reviewed identity
// and definition, even when an earlier invocation submitted the CRD.
func (k client) awaitDefinitions(ctx context.Context) error {
	if len(k.config.ApplicationAPIs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, o := range k.desired() {
		if o.Kind != "CustomResourceDefinition" {
			continue
		}
		for {
			live, err := k.stable(ctx, o)
			if err != nil {
				return err
			}
			if changed, e := inspect(o, live); e != nil || changed != nil {
				return errConcurrent
			}
			if field(condition(live, "Established"), "status") == "True" {
				break
			}
			if field(condition(live, "NamesAccepted"), "status") == "False" {
				return fmt.Errorf("Kubernetes rejected the names for %s", o.Metadata.Name)
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("waiting for %s to be established, rerun chomage", o.Metadata.Name)
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	return nil
}
