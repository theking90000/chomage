package resources

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"time"

	"k8s.io/apiextensions-apiserver/pkg/apihelpers"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apply "k8s.io/apiextensions-apiserver/pkg/client/applyconfiguration/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
)

// Definitions reconciles the v1 CRDs in a YAML filesystem. It never deletes CRDs.
// Reuse the reconciler across sequential passes.
func Definitions(files fs.FS) base.Reconciler { return &definitions{files: files} }

type definitions struct {
	files      fs.FS
	api        *clientset.Clientset
	configHash [sha256.Size]byte
}

func (d *definitions) Reconcile(ctx context.Context) (base.Result, error) {
	env, ok := base.EnvironmentFrom[Environment](ctx)
	if !ok {
		return base.Result{}, errors.New("missing resources environment")
	}
	hash := sha256.Sum256(env.Kubeconfig)
	if d.api == nil || hash != d.configHash {
		cfg, err := clientcmd.RESTConfigFromKubeConfig(env.Kubeconfig)
		if err != nil {
			return base.Result{}, err
		}
		d.api, err = clientset.NewForConfig(cfg)
		if err != nil {
			return base.Result{}, err
		}
		d.configHash = hash
	}

	group, err := d.load()
	if err != nil {
		return base.Result{}, err
	}
	return group.Reconcile(ctx)
}

// Read the entire set before allowing any definition to write.
func (d *definitions) load() (compose.Group, error) {
	var group compose.Group
	seen := map[string]bool{}
	err := fs.WalkDir(d.files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || (path.Ext(name) != ".yaml" && path.Ext(name) != ".yml") {
			return err
		}
		file, err := d.files.Open(name)
		if err != nil {
			return err
		}
		defer file.Close()
		docs := yaml.NewYAMLReader(bufio.NewReader(file))
		for {
			data, err := docs.Read()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			var crd *v1.CustomResourceDefinition
			if err := yaml.UnmarshalStrict(data, &crd); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if crd == nil {
				continue
			}
			if crd.APIVersion != v1.SchemeGroupVersion.String() || crd.Kind != "CustomResourceDefinition" ||
				crd.Name == "" || len(crd.Spec.Versions) == 0 {
				return fmt.Errorf("%s: expected a named v1 CRD with versions", name)
			}
			if seen[crd.Name] {
				return fmt.Errorf("%s: duplicate CRD %s", name, crd.Name)
			}
			seen[crd.Name] = true
			group = append(group, definition{d.api, crd})
		}
	})
	return group, err
}

type definition struct {
	api *clientset.Clientset
	crd *v1.CustomResourceDefinition
}

func (d definition) Reconcile(ctx context.Context) (base.Result, error) {
	const manager = "chomage-definitions"
	crds := d.api.ApiextensionsV1().CustomResourceDefinitions()
	// Round-trip through the API spec so omitted zero values match the server.
	name := d.crd.Name
	want := apply.CustomResourceDefinition(name).WithLabels(d.crd.Labels).WithAnnotations(d.crd.Annotations)
	spec, err := json.Marshal(d.crd.Spec)
	if err != nil {
		return base.Result{}, err
	}
	if err := json.Unmarshal(spec, &want.Spec); err != nil {
		return base.Result{}, err
	}

	live, err := crds.Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		// A concurrent creation must not turn this apply into an update.
		want.WithResourceVersion("0")
	case err != nil:
		return base.Result{}, err
	default:
		// Compare only fields managed by this publisher, excluding server defaults.
		owned, err := apply.ExtractCustomResourceDefinition(live, manager)
		if err != nil {
			return base.Result{}, err
		}
		if owned.Spec == nil || live.DeletionTimestamp != nil {
			return base.Result{State: base.Blocked, Message: name + " is unmanaged or terminating"}, nil
		}
		if equality.Semantic.DeepEqual(owned, want) {
			return d.ready(ctx, live)
		}
		want.WithResourceVersion(live.ResourceVersion)
	}

	_, err = crds.Apply(ctx, want, metav1.ApplyOptions{FieldManager: manager})
	if apierrors.IsConflict(err) || apierrors.IsInvalid(err) || apierrors.IsForbidden(err) {
		return base.Result{State: base.Blocked, Message: err.Error()}, nil
	}
	if err != nil {
		return base.Result{}, err
	}
	slog.DebugContext(ctx, "Applied resource definition", "name", name)
	// The next pass verifies the stored definition and discovery before use.
	return base.Result{State: base.Pending, Message: "Published " + name}, nil
}

func (d definition) ready(ctx context.Context, live *v1.CustomResourceDefinition) (base.Result, error) {
	result := base.Result{State: base.Converged}
	err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		if c := apihelpers.FindCRDCondition(live, v1.NamesAccepted); c != nil && c.Status == v1.ConditionFalse {
			result = base.Result{State: base.Blocked, Message: live.Name + ": " + c.Message}
			return true, nil
		}
		if apihelpers.IsCRDConditionTrue(live, v1.Established) {
			return d.discovered(ctx)
		}
		next, err := d.api.ApiextensionsV1().CustomResourceDefinitions().Get(ctx, live.Name, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		if next.UID != live.UID || next.Generation != live.Generation {
			result = base.Result{State: base.Pending, Message: live.Name + " changed during establishment"}
			return true, nil
		}
		live = next
		return false, nil
	})
	if err != nil {
		return base.Result{}, fmt.Errorf("waiting for %s: %w", d.crd.Name, err)
	}
	return result, nil
}

func (d definition) discovered(ctx context.Context) (bool, error) {
	spec := d.crd.Spec
	for _, version := range spec.Versions {
		if !version.Served {
			continue
		}
		list, err := d.api.ServerResourcesForGroupVersionWithContext(ctx, spec.Group+"/"+version.Name)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !slices.ContainsFunc(list.APIResources, func(r metav1.APIResource) bool {
			return r.Name == spec.Names.Plural && r.Kind == spec.Names.Kind
		}) {
			return false, nil
		}
	}
	return true, nil
}
