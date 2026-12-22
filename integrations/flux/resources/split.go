package resources

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	"github.com/fluxcd/pkg/apis/kustomize"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	ExtensionBinding    = "chomage-extensions"
	ExtensionReconciler = "chomage-extension-sync"
)

// Both inventories follow the same Git revision. A missing third-party CRD
// must not block the Application that provides it, even in the same YAML file.
func declarationSync(name, account string, dependencies []kustomizev1.DependencyReference) kubernetes.Object {
	return kubernetes.Resource(kustomizev1.GroupVersion.String(), "Kustomization", coreapi.DefaultSync, name, kubernetes.Fields{
		"spec": fluxSpec(kustomizev1.KustomizationSpec{
			Interval: metav1.Duration{Duration: time.Minute}, Timeout: &metav1.Duration{Duration: 2 * time.Minute}, Path: "./", Prune: true, DeletionPolicy: "Orphan",
			ServiceAccountName: account, TargetNamespace: coreapi.DefaultWorkloads, DependsOn: dependencies,
			SourceRef: kustomizev1.CrossNamespaceSourceReference{Kind: "GitRepository", Name: Binding},
			Patches:   declarationPatches(name),
		}),
	})
}

func declarationPatches(name string) []kustomize.Patch {
	groups := map[string]bool{}
	for _, d := range intent.ResourceKinds() {
		groups[regexp.QuoteMeta(d.Group)] = true
	}
	distribution := &kustomize.Selector{Group: "^(" + strings.Join(slices.Sorted(maps.Keys(groups)), "|") + ")$"}
	// Strategic deletion requires a resource-shaped patch. The selector
	// supplies the actual identity of each document to remove.
	const remove = "apiVersion: v1\nkind: Resource\nmetadata: {name: ignored}\n$patch: delete"
	if name == ExtensionBinding {
		return []kustomize.Patch{{Target: distribution, Patch: remove}}
	}
	// Kustomize can negate a label selector but not a group selector.
	// Derive the marker solely from the API group and strip it before apply.
	const mark = "apiVersion: v1\nkind: Resource\nmetadata:\n  name: ignored\n  labels:\n    chomage.dev/distribution: 'true'"
	const unmark = `[{"op":"remove","path":"/metadata/labels/chomage.dev~1distribution"}]`
	return []kustomize.Patch{
		{Target: &kustomize.Selector{LabelSelector: "chomage.dev/distribution"}, Patch: unmark},
		{Target: distribution, Patch: mark},
		{Target: &kustomize.Selector{LabelSelector: "!chomage.dev/distribution"}, Patch: remove},
		{Target: distribution, Patch: unmark},
	}
}
