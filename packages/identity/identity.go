// Package identity unlocks age identities for one child reconciler.
package identity

import (
	"bufio"
	"context"
	"embed"
	"fmt"
	"os"

	"filippo.io/age"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

var identities = schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "identities"}

// Mounted replaces inherited identities with the single age identity at path.
// Reopen the file each pass to follow Secret volume rotation.
func Mounted(path string, child base.Reconciler) base.Reconciler {
	return mounted{path, child}
}

type mounted struct {
	path  string
	child base.Reconciler
}

func (m mounted) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	file, err := os.Open(m.path)
	if err != nil {
		return base.Result{State: base.Blocked, Message: err.Error()}, nil
	}
	id, err := parseIdentity(file)
	file.Close()
	if err != nil {
		return base.Result{State: base.Blocked, Message: m.path + ": " + err.Error()}, nil
	}
	return m.child.Reconcile(credentials.WithIdentities(ctx, id))
}

// Resources maintains only the Identity CRD, without unlocking any identities.
func Resources() base.Reconciler { return resources.Definitions(definitions) }

// New maintains the Identity definition and scopes the cache to this execution.
func New(child base.Reconciler) base.Reconciler {
	return compose.Sequential{Resources(), &reconciler{child: child}}
}

type revision struct {
	uid     types.UID
	version string
}

type reconciler struct {
	child base.Reconciler
	cache map[revision]age.Identity
}

func (r *reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	list, err := api.Resource(identities).List(ctx, metav1.ListOptions{})
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return base.Result{State: base.Blocked, Message: "list Identity: access denied"}, nil
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("list Identity: %s", apierrors.ReasonForError(err))
	}
	if list.GetContinue() != "" {
		return base.Result{State: base.Unknown, Message: "incomplete Identity list"}, nil
	}

	previous := r.cache
	r.cache = make(map[revision]age.Identity)
	var grants []age.Identity
	var blocked []base.Result
	var changed bool
	input := bufio.NewReader(os.Stdin)
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		rev := revision{obj.GetUID(), obj.GetResourceVersion()}
		if rev.uid == "" || rev.version == "" {
			return base.Result{State: base.Unknown, Message: "incomplete Identity metadata"}, nil
		}
		id, cached := previous[rev]
		if !cached {
			if err := ctx.Err(); err != nil {
				return base.Result{}, err
			}
			id, err = unlock(obj, input)
			if ctx.Err() != nil {
				return base.Result{}, ctx.Err()
			}
			if err != nil {
				blocked = append(blocked, base.Result{State: base.Blocked, Message: "Identity/" + obj.GetName() + ": " + err.Error()})
				continue
			}
			changed = true
		}
		r.cache[rev] = id // A cached nil remembers an explicit skip.
		if id != nil {
			grants = append(grants, id)
		}
	}
	if len(blocked) != 0 {
		return compose.Merge(blocked...), nil
	}
	// Intent may have changed during a prompt. Reobserve before granting access.
	if changed {
		return base.Result{State: base.Pending}, nil
	}
	return r.child.Reconcile(credentials.WithIdentities(ctx, grants...))
}
