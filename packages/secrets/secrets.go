// Package secrets fills individual keys requested by Kubernetes Secret annotations.
package secrets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/kubernetes"
)

const prefix = "credentials.chomage.dev/"

var secrets = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

func New() base.Reconciler { return kubernetes.Reconciler(reconcile) }

func reconcile(ctx context.Context, client dynamic.Interface) (base.Result, error) {
	api := client.Resource(secrets)
	opts := metav1.ListOptions{Limit: 100}
	var results []base.Result
	for {
		list, err := api.List(ctx, opts)
		if err != nil {
			// Preserve transport failures for the Kubernetes reconciler.
			// Keep API response bodies out of diagnostics.
			var request *url.Error
			if errors.As(err, &request) {
				return base.Result{}, fmt.Errorf("list Secrets: %w", err)
			}
			return base.Result{}, fmt.Errorf("list Secrets: %s", apierrors.ReasonForError(err))
		}
		for i := range list.Items {
			obj := &list.Items[i]
			if obj.GetDeletionTimestamp() != nil {
				continue
			}
			for annotation, name := range obj.GetAnnotations() {
				key, ok := requestedKey(obj, annotation)
				if !ok {
					continue
				}
				result, err := fill(ctx, api.Namespace(obj.GetNamespace()), obj, key, name)
				if err != nil {
					return base.Result{}, err
				}
				results = append(results, result)
				// A patch changes the resource version. Reobserve before another write.
				if result.State == base.Pending {
					break
				}
			}
		}
		opts.Continue = list.GetContinue()
		if opts.Continue == "" {
			return compose.Merge(results...), nil
		}
	}
}

func requestedKey(obj *unstructured.Unstructured, annotation string) (string, bool) {
	key, ok := strings.CutPrefix(annotation, prefix)
	// Annotation names cannot start with a dot. Docker pull Secrets
	// require the leading dot in the data key.
	if key == "dockerconfigjson" && obj.Object["type"] == "kubernetes.io/dockerconfigjson" {
		key = ".dockerconfigjson"
	}
	return key, ok
}

func fill(ctx context.Context, api dynamic.ResourceInterface, obj *unstructured.Unstructured, key, name string) (base.Result, error) {
	target := "Secret " + obj.GetNamespace() + "/" + obj.GetName() + " key " + key
	if len(validation.IsConfigMapKey(key)) != 0 {
		return base.Result{State: base.Blocked, Message: target + " has an invalid credential reference"}, nil
	}
	live, found, err := unstructured.NestedString(obj.Object, "data", key)
	if err != nil {
		return base.Result{}, errors.New(target + " has invalid data")
	}
	// Only the request and current bytes are observable. Another agent may
	// have delivered them using a different inventory or identity.
	filled := found && !(key == ".dockerconfigjson" && live == "e30=")
	unavailable := func(state base.State, reason string) base.Result {
		if filled {
			reason += " (existing data may be stale)"
		}
		return base.Result{State: state, Message: target + ": " + reason}
	}
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return unavailable(base.Blocked, "invalid credential reference"), nil
	}
	value, err := credentials.Resolve(ctx, credentials.Ref{Name: name})
	if errors.Is(err, credentials.ErrNoMatchingIdentity) {
		// Leave an already filled key to the agent with the matching identity.
		state := base.Unknown
		if filled {
			state = base.Converged
		}
		return unavailable(state, "needs another identity for Credential/"+name), nil
	}
	if err != nil {
		return unavailable(base.Blocked, err.Error()), nil
	}
	defer clear(value)
	encoded := base64.StdEncoding.EncodeToString(value)
	if found && live == encoded {
		return base.Result{State: base.Converged}, nil
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]string{"resourceVersion": obj.GetResourceVersion()},
		"data":     map[string]string{key: encoded},
	})
	if err != nil {
		return base.Result{}, err
	}
	defer clear(patch)
	_, err = api.Patch(ctx, obj.GetName(), types.MergePatchType, patch, metav1.PatchOptions{FieldManager: "chomage-secrets"})
	if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
		return base.Result{State: base.Unknown, Message: target + " changed"}, nil
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("patch %s: %s", target, apierrors.ReasonForError(err))
	}
	return base.Result{State: base.Pending}, nil
}
