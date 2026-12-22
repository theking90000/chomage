package main

import (
	"context"
	"errors"
	"reflect"

	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

func (c *reconciler) definitions(ctx context.Context, a approvals, providers map[string]*provider) error {
	// Never choose a winner by list order. Even different resources in
	// the same group must agree on one provider.
	groups := map[string]*provider{}
	for _, p := range providers {
		for _, d := range p.definitions {
			if other := groups[d.Spec.Group]; other != nil && other != p {
				other.Reason, p.Reason = "DefinitionConflict", "DefinitionConflict"
			}
			groups[d.Spec.Group] = p
		}
	}
	live, err := c.inventory(ctx, a.instance, groups)
	if err != nil {
		return err
	}
	for _, p := range providers {
		if p.Reason != "" {
			continue
		}
		p.Reason = "Ready"
		var changes []*v1.CustomResourceDefinition
		for _, d := range p.definitions {
			current := live[d.Name]
			switch {
			case current == nil:
				changes = append(changes, &v1.CustomResourceDefinition{
					ObjectMeta: metav1.ObjectMeta{Name: d.Name, Labels: p.labels(a.instance)},
					Spec:       *d.Spec.DeepCopy(),
				})
			case !reflect.DeepEqual(current.Spec, d.Spec):
				// Changing the identity or storage version requires migration.
				// Only the schema of the existing version may change.
				change := current.DeepCopy()
				if len(change.Spec.Versions) == 1 {
					change.Spec.Versions[0].Schema = d.Spec.Versions[0].Schema.DeepCopy()
				}
				if !reflect.DeepEqual(change.Spec, d.Spec) {
					p.Reason = "DefinitionConflict"
					continue
				}
				changes = append(changes, change)
			case !established(current) && p.Reason == "Ready":
				p.Reason = "WaitingForEstablishment"
			}
		}
		if len(changes) > 0 && p.Reason != "DefinitionConflict" {
			p.Reason = c.apply(ctx, a, p, changes)
		}
		if p.Reason == "Ready" {
			for _, d := range p.definitions {
				p.Definitions = append(p.Definitions, d.Name)
			}
		}
	}
	return nil
}

// Definitions have no owner references. Removing a CRD would destroy every
// instance of it. A withdrawn or recreated provider cannot adopt retained data.
func (p *provider) labels(instance string) map[string]string {
	return map[string]string{ownerLabel: catalog.Owner, instanceLabel: instance,
		intent.ApplicationLabel: p.name, intent.ApplicationUIDLabel: p.UID}
}

func established(d *v1.CustomResourceDefinition) bool {
	for _, condition := range d.Status.Conditions {
		if condition.Type == v1.Established {
			return condition.Status == v1.ConditionTrue
		}
	}
	return false
}

// A group can already be served by an aggregated API or contain another
// provider's CRDs, including definitions absent from today's intent.
func (c *reconciler) inventory(ctx context.Context, instance string, groups map[string]*provider) (map[string]*v1.CustomResourceDefinition, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	var services unstructured.UnstructuredList
	services.SetAPIVersion("apiregistration.k8s.io/v1")
	services.SetKind("APIServiceList")
	if err := c.live.List(ctx, &services); err != nil {
		return nil, err
	}
	if services.GetContinue() != "" {
		return nil, errors.New("incomplete APIService list")
	}
	for _, svc := range services.Items {
		spec, _ := svc.Object["spec"].(map[string]any)
		group, _ := spec["group"].(string)
		if p := groups[group]; p != nil && spec["service"] != nil {
			p.Reason = "DefinitionConflict"
		}
	}
	live := map[string]*v1.CustomResourceDefinition{}
	var cursor string
	for {
		var page v1.CustomResourceDefinitionList
		if err := c.live.List(ctx, &page, client.Limit(8), client.Continue(cursor)); err != nil {
			return nil, err
		}
		for i := range page.Items {
			d := &page.Items[i]
			p := groups[d.Spec.Group]
			if p == nil {
				continue
			}
			if d.UID == "" || d.ResourceVersion == "" || d.DeletionTimestamp != nil || len(d.OwnerReferences) > 0 {
				p.Reason = "DefinitionConflict"
			}
			for key, value := range p.labels(instance) {
				if d.Labels[key] != value {
					p.Reason = "DefinitionConflict"
				}
			}
			live[d.Name] = d
		}
		if page.Continue == "" {
			if page.RemainingItemCount != nil && *page.RemainingItemCount != 0 {
				return nil, errors.New("incomplete CRD list")
			}
			return live, nil
		}
		if page.Continue == cursor {
			return nil, errors.New("invalid CRD pagination")
		}
		cursor = page.Continue
	}
}

func (c *reconciler) apply(ctx context.Context, a approvals, p *provider, changes []*v1.CustomResourceDefinition) string {
	for _, change := range changes {
		// Registry pulls may take time. Reconsider the selected provider
		// against fresh approvals and the current release before writing.
		current, err := c.approvals(ctx)
		app := controller.Resource("Application")
		if err != nil || current.instance != a.instance || c.get(ctx, p.name, app) != nil ||
			string(app.GetUID()) != p.UID || app.GetGeneration() != p.Generation {
			return "ProviderChanged"
		}
		verified := c.discover(ctx, current, app)
		if verified.Reason != "" || verified.key != p.key {
			return "ProviderChanged"
		}
		if change.ResourceVersion == "" {
			err = c.api.Create(ctx, change)
		} else {
			err = c.api.Update(ctx, change)
		}
		if err != nil {
			return "DefinitionWriteUnconfirmed"
		}
	}
	// The next observation verifies identity, schema and establishment.
	return "WaitingForEstablishment"
}
