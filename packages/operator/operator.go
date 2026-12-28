// Package operator maintains a self-updating Chomage distribution.
package operator

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"fmt"
	"strings"
	"text/template"

	"filippo.io/age"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/publish"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

//go:embed installation.yaml.tmpl
var manifest string

var installation = template.Must(template.New("installation").Parse(manifest))

var operators = schema.GroupVersionResource{Group: "operator.chomage.dev", Version: "v1", Resource: "operators"}

const (
	namespace = "chomage-system"
	secret    = "chomage-identity"
	manager   = "chomage-operator"
	owner     = "operator.chomage.dev/name"
)

// New publishes the Operator definition and maintains one installation.
// The current distribution grants cluster-admin to its ServiceAccount.
func New() base.Reconciler {
	return compose.Sequential{resources.Definitions(definitions), reconciler{}}
}

// WithIdentity also provisions the optional age key. Both reconcilers need
// the definition, but neither depends on the other's convergence.
func WithIdentity() base.Reconciler {
	return compose.Sequential{resources.Definitions(definitions), compose.Group{
		reconciler{}, Identity(),
	}}
}

// Identity supplies the optional age key independently of installation.
func Identity() base.Reconciler { return reconciler{identity: true} }

type reconciler struct{ identity bool }

func (r reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	inventory, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	source, err := current(ctx, inventory)
	if err != nil {
		return base.Result{}, err
	}
	if source == nil || r.identity && source.identity == "" {
		return base.Result{State: base.Converged}, nil
	}
	client, err := kubernetes.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	defer client.Close()
	if r.identity {
		return source.provision(ctx, client)
	}
	return source.install(ctx, client)
}

type declaration struct {
	inventory       dynamic.Interface
	object          *unstructured.Unstructured
	image, identity string
}

func current(ctx context.Context, inventory dynamic.Interface) (*declaration, error) {
	list, err := inventory.Resource(operators).List(ctx, metav1.ListOptions{Limit: 2})
	if err != nil {
		return nil, fmt.Errorf("list Operators: %w", err)
	}
	if list.GetContinue() != "" || len(list.Items) > 1 {
		return nil, fmt.Errorf("multiple Operators target the same installation")
	}
	if len(list.Items) == 0 || list.Items[0].GetDeletionTimestamp() != nil {
		return nil, nil
	}
	obj := &list.Items[0]
	image, _, err := unstructured.NestedString(obj.Object, "spec", "image")
	if err != nil || image == "" || strings.ContainsAny(image, " \n\t\r") {
		return nil, fmt.Errorf("invalid image in Operator/%s", obj.GetName())
	}
	id, found, err := unstructured.NestedString(obj.Object, "spec", "identity")
	if err != nil || found && len(validation.IsDNS1123Subdomain(id)) != 0 {
		return nil, fmt.Errorf("invalid identity in Operator/%s", obj.GetName())
	}
	return &declaration{inventory, obj, image, id}, nil
}

func (d *declaration) install(ctx context.Context, client dynamic.Interface) (base.Result, error) {
	crd, err := definitions.ReadFile("crds/operators.yaml")
	if err != nil {
		return base.Result{}, err
	}
	var objects publish.Declarations
	if err := objects.Decode(string(crd)); err != nil {
		return base.Result{}, err
	}
	// The two APIs may be the same. Never copy a UID, resource version or status.
	obj := unstructured.Unstructured{}
	obj.SetGroupVersionKind(operators.GroupVersion().WithKind("Operator"))
	obj.SetName(d.object.GetName())
	obj.Object["spec"] = d.object.Object["spec"]
	objects = append(objects, obj)
	var rendered strings.Builder
	if err := installation.Execute(&rendered, struct{ Image, Identity string }{d.image, d.identity}); err != nil {
		return base.Result{}, err
	}
	if err := objects.Decode(rendered.String()); err != nil {
		return base.Result{}, err
	}
	for i := range objects {
		want := &objects[i]
		result, err := d.ensure(ctx, client, want)
		if err != nil || result.State != base.Converged {
			return result, err
		}
	}
	return base.Result{State: base.Converged}, nil
}

func (d *declaration) provision(ctx context.Context, client dynamic.Interface) (base.Result, error) {
	key, err := credentials.Resolve(ctx, credentials.Ref{Name: d.identity})
	if err != nil {
		return base.Result{}, err
	}
	defer clear(key)
	ids, err := age.ParseIdentities(bytes.NewReader(key))
	if err != nil || len(ids) != 1 {
		return base.Result{State: base.Blocked, Message: "expected one age identity in Credential/" + d.identity}, nil
	}
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("v1")
	obj.SetKind("Secret")
	obj.SetName(secret)
	obj.SetNamespace(namespace)
	obj.Object["data"] = map[string]any{d.identity: base64.StdEncoding.EncodeToString(key)}
	return d.ensure(ctx, client, obj)
}
