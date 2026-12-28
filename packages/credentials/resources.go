package credentials

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base32"
	"errors"
	"io/fs"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	crypto "github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

func New() base.Reconciler { return resources.Definitions(definitions) }

var (
	keys       = schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "keys"}
	deliveries = schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "deliveries"}
)

// Request contains only immutable data from a specific API object.
type Request struct {
	Scope, Name, ID, Key, RecipientKey string
	Created                            time.Time
}

// TimeWindow bounds the observed time of a credential operation.
type TimeWindow struct{ Earliest, Latest time.Time }

var errExpired = errors.New("credential delivery expired or withdrawn")

func (w TimeWindow) before(end time.Time) error {
	if w.Earliest.IsZero() || w.Latest.Before(w.Earliest) || end.IsZero() {
		return errInvalid
	}
	if !w.Earliest.Before(end) {
		return errExpired
	}
	if !w.Latest.Before(end) {
		return errInvalid
	}
	return nil
}

// Assignment binds the authenticated creator, session and exclusive status
// writer to the original request. Until bounds release by the assignment.
// Withdrawal and cleanup authority are independent of release authority.
type Assignment struct {
	Request
	Principal, Session, Releaser string
	Until                        time.Time
	Time                         TimeWindow
	Withdrawn                    bool
	Cleanup                      bool
}

func (a Assignment) active() error {
	if a.Withdrawn {
		return errExpired
	}
	if a.Time.Earliest.Before(a.Created) || a.Until.IsZero() {
		return errInvalid
	}
	end := a.Created.Add(10 * time.Minute)
	if a.Until.Before(end) {
		end = a.Until
	}
	return a.Time.before(end)
}

func (a Assignment) binding(v Version) crypto.Binding {
	return crypto.Binding{Purpose: deliveryPurpose, Context: map[string]string{
		"scope": v.Scope, "owner": v.Owner, "key": v.Name, "request": a.ID,
		"principal": a.Principal, "recipientKey": a.RecipientKey, "releaser": a.Releaser,
	}}
}

// Collection uses a protected namespace. Authenticate reads the independent
// creator and sole-writer assignment for this UID. Observe must verify both
// the recipient's access and the custodian's access to this exact version
// before returning a Release. Return fs.ErrPermission on denial. Neither
// operation may trust request fields as provenance. Do not configure this
// boundary on a shared privileged API.
type Collection struct {
	API              dynamic.Interface
	Scope, Namespace string
	UID              types.UID
	Authenticate     func(context.Context, Request) (Assignment, error)
	Observe          func(context.Context, Assignment) (Release, error)
}

// Connect uses only the explicit Resources client environment.
func Connect(ctx context.Context) (dynamic.Interface, error) {
	env, ok := base.EnvironmentFrom[resources.Environment](ctx)
	if !ok {
		return nil, errAccess
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(env.Kubeconfig)
	if err != nil || cfg.Insecure || !strings.HasPrefix(cfg.Host, "https://") {
		return nil, errAccess
	}
	api, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, errAccess
	}
	return api, nil
}

func (c Collection) client(ctx context.Context) (dynamic.ResourceInterface, error) {
	if c.API == nil || !validID(c.Scope) || len(validation.IsDNS1123Label(c.Namespace)) != 0 || c.UID == "" || c.Authenticate == nil {
		return nil, errInvalid
	}
	ns, err := c.API.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}).Get(ctx, c.Namespace, metav1.GetOptions{})
	if err != nil {
		return nil, errAccess
	}
	if ns.GetName() != c.Namespace || ns.GetUID() != c.UID || ns.GetDeletionTimestamp() != nil {
		return nil, errInvalid
	}
	return c.API.Resource(deliveries).Namespace(c.Namespace), nil
}

func requestName(pin string) string {
	digest := sha256.Sum256([]byte(pin))
	return "d-" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest[:]))
}

func (c Collection) valid(o *unstructured.Unstructured, kind, name string) bool {
	return o.GetAPIVersion() == apiVersion && o.GetKind() == kind && o.GetNamespace() == c.Namespace && o.GetName() == name &&
		o.GetUID() != "" && o.GetResourceVersion() != "" && o.GetDeletionTimestamp() == nil && o.GetGenerateName() == "" &&
		len(o.GetOwnerReferences())+len(o.GetFinalizers()) == 0
}

type delivery struct {
	Assignment
	object *unstructured.Unstructured
	sealed string
}

// fetch checks both the exact spec and the immutable authenticated binding.
// A missing request is distinct from an inaccessible or malformed request.
func (c Collection) fetch(ctx context.Context, api dynamic.ResourceInterface, name string) (*delivery, error) {
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return nil, errInvalid
	}
	o, err := api.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, errAccess
	}
	spec, ok, err := unstructured.NestedStringMap(o.Object, "spec")
	if err != nil || !ok || len(spec) != 2 || !c.valid(o, "Delivery", name) ||
		len(validation.IsDNS1123Subdomain(spec["key"])) != 0 || !crypto.ValidRecipient(spec["recipientKey"]) ||
		name != requestName(spec["recipientKey"]) || o.GetCreationTimestamp().Time.IsZero() {
		return nil, errInvalid
	}
	req := Request{c.Scope, name, string(o.GetUID()), spec["key"], spec["recipientKey"], o.GetCreationTimestamp().Time}
	if !validID(req.ID) {
		return nil, errInvalid
	}
	a, err := c.Authenticate(ctx, req)
	if err != nil {
		return nil, err
	}
	if a.Request != req || !validID(a.Principal) || !validID(a.Session) || !validID(a.Releaser) {
		return nil, errInvalid
	}
	d := &delivery{Assignment: a, object: o}
	if _, present := o.Object["status"]; present {
		status, ok, err := unstructured.NestedStringMap(o.Object, "status")
		if err != nil || !ok || len(status) != 1 {
			return nil, errInvalid
		}
		if _, err = decode(status["sealed"]); err != nil {
			return nil, errInvalid
		}
		d.sealed = status["sealed"]
	}
	return d, nil
}

func (c Collection) release(ctx context.Context, a Assignment) (Release, Key, []byte, error) {
	if c.Observe == nil {
		return Release{}, Key{}, nil, errInvalid
	}
	o, err := c.API.Resource(keys).Namespace(c.Namespace).Get(ctx, a.Key, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return Release{}, Key{}, nil, errInvalid
	}
	if err != nil {
		return Release{}, Key{}, nil, errAccess
	}
	spec, ok, err := unstructured.NestedStringMap(o.Object, "spec")
	if err != nil || !ok || len(spec) != 2 || !c.valid(o, "Key", a.Key) {
		return Release{}, Key{}, nil, errInvalid
	}
	k := Key{spec["owner"], spec["sealed"]}
	r, err := c.Observe(ctx, a)
	if err != nil {
		return Release{}, Key{}, nil, err
	}
	if r.Scope != c.Scope || r.Name != a.Key || r.Principal != a.Principal || r.Session != a.Session || r.Releaser != a.Releaser ||
		r.Time != a.Time {
		return Release{}, Key{}, nil, errInvalid
	}
	raw, err := k.message(r.Version)
	if err != nil {
		return Release{}, Key{}, nil, err
	}
	if err := r.check(raw); err != nil {
		return Release{}, Key{}, nil, err
	}
	return r, k, raw, nil
}

func failure(ctx context.Context, err error) (base.Result, error) {
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	if errors.Is(err, fs.ErrPermission) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return base.Result{State: base.Blocked, Message: "credential access denied"}, nil
	}
	switch err {
	case errExpired:
		return base.Result{State: base.Blocked, Message: errExpired.Error()}, nil
	case errInvalid:
		return base.Result{Message: "need verified credential and assignment"}, nil
	case crypto.ErrLocked:
		return base.Result{State: base.Blocked, Message: "unlock the assigned opener"}, nil
	case crypto.ErrInvalid:
		return base.Result{State: base.Blocked, Message: "credential authentication failed"}, nil
	}
	return base.Result{}, errAccess
}

func (c Collection) remove(ctx context.Context, api dynamic.ResourceInterface, d *delivery) (base.Result, error) {
	if !d.Cleanup {
		return base.Result{State: base.Blocked, Message: "delivery cleanup denied"}, nil
	}
	uid, rv := d.object.GetUID(), d.object.GetResourceVersion()
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	err := api.Delete(ctx, d.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
	if err != nil {
		_, readErr := api.Get(ctx, d.Name, metav1.GetOptions{})
		if !apierrors.IsNotFound(readErr) {
			return failure(ctx, errAccess)
		}
	}
	return base.Result{State: base.Pending}, nil
}
