// GitWatch connects a public HTTPS path to a Flux webhook receiver.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

type object = map[string]any

const namespace = "flux-system"
const token = "credentials.chomage.dev/token"

var (
	watches      = schema.GroupVersionResource{Group: "git.chomage.dev", Version: "v1", Resource: "gitwatches"}
	syncs        = schema.GroupVersionResource{Group: "git.chomage.dev", Version: "v1", Resource: "gitsyncs"}
	repositories = schema.GroupVersionResource{Group: "source.toolkit.fluxcd.io", Version: "v1", Resource: "gitrepositories"}
	secrets      = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
	receivers    = schema.GroupVersionResource{Group: "notification.toolkit.fluxcd.io", Version: "v1", Resource: "receivers"}
	routes       = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, events, err := controller.InCluster(10 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	cfg := controller.Config{Interval: 30 * time.Second, Timeout: time.Minute, Watches: []controller.Watch{{Resource: watches, GenerationOnly: true}}}
	if err := cfg.Run(ctx, agent{client}, events); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

type agent struct{ client dynamic.Interface }

func (a agent) Reconcile(ctx context.Context) (base.Result, error) {
	list, err := a.client.Resource(watches).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	var group compose.Group
	for i := range list.Items {
		w := &list.Items[i]
		if w.GetDeletionTimestamp() == nil {
			group = append(group, watch{a, w})
		}
	}
	return group.Reconcile(ctx)
}

type watch struct {
	agent
	parent *u.Unstructured
}

func (w watch) Reconcile(ctx context.Context) (base.Result, error) {
	if w.parent.GetUID() == "" || w.parent.GetResourceVersion() == "" {
		return base.Result{State: base.Unknown, Message: "incomplete GitWatch identity"}, nil
	}
	url, reason, pending := w.apply(ctx)
	ready := reason == "Ready"
	status := object{"ready": ready, "reason": reason, "url": url, "observedGeneration": w.parent.GetGeneration()}
	// Withdrawal clears readiness immediately, even while cleanup is pending.
	if reason != "" && !reflect.DeepEqual(w.parent.Object["status"], status) {
		w.parent.Object["status"] = status
		_, err := w.client.Resource(watches).UpdateStatus(ctx, w.parent, meta.UpdateOptions{})
		if err != nil {
			return base.Result{}, err
		}
		return base.Result{State: base.Pending}, nil
	}
	if pending {
		return base.Result{State: base.Pending}, nil
	}
	if !ready {
		return base.Result{State: base.Blocked, Message: "GitWatch/" + w.parent.GetName() + ": " + reason}, ctx.Err()
	}
	return base.Result{State: base.Converged}, nil
}

func (w watch) apply(ctx context.Context) (string, string, bool) {
	spec := w.parent.Object["spec"].(object)
	ingress := spec["ingress"].(object)
	target := spec["gitSync"].(string)
	name := "git-watch-" + string(w.parent.GetUID())
	sync, err := w.client.Resource(syncs).Get(ctx, target, meta.GetOptions{})
	if missing(err) {
		return w.withdraw(ctx, name, "Missing GitSync/"+target)
	}
	if err != nil {
		return "", "get GitSync/" + target + ": " + string(apierrors.ReasonForError(err)), false
	}
	if sync.GetUID() == "" {
		return "", "Incomplete GitSync identity", false
	}
	if sync.GetDeletionTimestamp() != nil {
		return w.withdraw(ctx, name, "Terminating GitSync/"+target)
	}
	if spec["credentials"] == field(sync, "spec", "credentials") {
		return w.withdraw(ctx, name, "Requires separate webhook Credential")
	}
	repo, err := w.client.Resource(repositories).Namespace(namespace).Get(ctx, target, meta.GetOptions{})
	if missing(err) {
		return w.withdraw(ctx, name, "Missing GitRepository/"+target)
	}
	if err != nil {
		return "", "get GitRepository/" + target + ": " + string(apierrors.ReasonForError(err)), false
	}
	if repo.GetDeletionTimestamp() != nil || !meta.IsControlledBy(repo, sync) {
		return w.withdraw(ctx, name, "Requires active GitRepository/"+target+" controlled by GitSync/"+target)
	}
	secret, reason, changed := w.ensure(ctx, secrets, "Secret", name, nil)
	if reason != "" || changed {
		return "", reason, changed
	}
	if field(secret, "data", "token") == "" {
		return "", "Waiting for Secret/" + name + " token", false
	}
	event := map[string]string{"github": "push", "gitlab": "Push Hook"}[spec["provider"].(string)]
	receiver, reason, changed := w.ensure(ctx, receivers, "Receiver", name, object{
		"type": spec["provider"], "events": []any{event}, "interval": "1m",
		"secretRef": object{"name": name},
		"resources": []any{object{"kind": "GitRepository", "name": target}},
	})
	if reason != "" || changed {
		return "", reason, changed
	}
	path := field(receiver, "status", "webhookPath")
	conditions, _, _ := u.NestedSlice(receiver.Object, "status", "conditions")
	if !strings.HasPrefix(path, "/hook/") || !current(conditions, receiver.GetGeneration(), "Ready") {
		return "", "ReceiverPending", false
	}
	public, _ := ingress["path"].(string)
	if public == "" {
		public = path
	}
	url := "https://" + ingress["domain"].(string) + public
	route, reason, changed := w.ensure(ctx, routes, "HTTPRoute", name, routeSpec(ingress, public, path))
	if reason != "" || changed {
		return url, reason, changed
	}
	parents, _, _ := u.NestedSlice(route.Object, "status", "parents")
	for _, p := range parents {
		parent := p.(object)
		ref, _, _ := u.NestedMap(parent, "parentRef")
		conditions, _, _ := u.NestedSlice(parent, "conditions")
		if parent["controllerName"] == "ingress.chomage.dev/controller" && ref["name"] == ingress["edge"] &&
			ref["group"] == "edge.chomage.dev" && ref["kind"] == "Edge" && ref["namespace"] == nil &&
			current(conditions, route.GetGeneration(), "Accepted", "ResolvedRefs", "TLSReady", "DNSReady", "Programmed") {
			return url, "Ready", false
		}
	}
	return url, "IngressPending", false
}

func field(obj *u.Unstructured, path ...string) string {
	value, _, _ := u.NestedString(obj.Object, path...)
	return value
}

func current(conditions []any, generation int64, kinds ...string) bool {
	for _, kind := range kinds {
		ok := false
		for _, item := range conditions {
			c := item.(object)
			if c["type"] == kind && c["status"] == "True" && c["observedGeneration"] == generation {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func routeSpec(ingress object, public, path string) object {
	rule := object{
		"matches":     []any{object{"path": object{"type": "Exact", "value": public}}},
		"backendRefs": []any{object{"group": "", "kind": "Service", "name": "webhook-receiver", "port": int64(80), "weight": int64(1)}},
	}
	if public != path {
		rule["filters"] = []any{object{"type": "URLRewrite", "urlRewrite": object{"path": object{"type": "ReplaceFullPath", "replaceFullPath": path}}}}
	}
	return object{
		"parentRefs": []any{object{"group": "edge.chomage.dev", "kind": "Edge", "name": ingress["edge"]}},
		"hostnames":  []any{ingress["domain"]}, "rules": []any{rule},
	}
}

// Only change children controlled by this GitWatch UID. Kubernetes garbage
// collection withdraws them on deletion. Secrets owns the token bytes.
func (w watch) ensure(ctx context.Context, gvr schema.GroupVersionResource, kind, name string, spec object) (*u.Unstructured, string, bool) {
	api := w.client.Resource(gvr).Namespace(namespace)
	child, err := api.Get(ctx, name, meta.GetOptions{})
	target := kind + "/" + name
	create := missing(err)
	if create {
		child = &u.Unstructured{Object: object{"apiVersion": gvr.GroupVersion().String(), "kind": kind}}
		child.SetName(name)
		child.SetNamespace(namespace)
		owner := meta.NewControllerRef(w.parent, watches.GroupVersion().WithKind("GitWatch"))
		owner.BlockOwnerDeletion = nil
		child.SetOwnerReferences([]meta.OwnerReference{*owner})
	} else if err != nil {
		return nil, "get " + target + ": " + string(apierrors.ReasonForError(err)), false
	} else if !meta.IsControlledBy(child, w.parent) || child.GetDeletionTimestamp() != nil {
		return nil, "Ownership conflict on " + target, false
	}
	if gvr == secrets {
		annotations := child.GetAnnotations()
		credential := field(w.parent, "spec", "credentials")
		if annotations[token] == credential {
			return child, "", false
		}
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[token] = credential
		child.SetAnnotations(annotations)
		// Never carry a previous credential's token into a new request.
		u.RemoveNestedField(child.Object, "data", "token")
	} else {
		// Enforce the Ingress defaults even if a route has drifted to HTTP only.
		annotations := child.GetAnnotations()
		if gvr == routes && (annotations["ingress.chomage.dev/https"] != "" || annotations["ingress.chomage.dev/dns"] != "") {
			delete(annotations, "ingress.chomage.dev/https")
			delete(annotations, "ingress.chomage.dev/dns")
			child.SetAnnotations(annotations)
		} else if reflect.DeepEqual(child.Object["spec"], spec) {
			return child, "", false
		}
		child.Object["spec"] = spec
	}
	if !w.unchanged(ctx) {
		return nil, "GitWatch changed or unavailable", false
	}
	if create {
		_, err = api.Create(ctx, child, meta.CreateOptions{})
	} else {
		_, err = api.Update(ctx, child, meta.UpdateOptions{})
	}
	if err != nil {
		return nil, "write " + target + ": " + string(apierrors.ReasonForError(err)), false
	}
	return nil, "", true
}

func missing(err error) bool {
	return apierrors.IsNotFound(err) && !apierrors.IsUnexpectedServerError(err)
}

func (w watch) unchanged(ctx context.Context) bool {
	latest, err := w.client.Resource(watches).Get(ctx, w.parent.GetName(), meta.GetOptions{})
	return err == nil && latest.GetUID() == w.parent.GetUID() && latest.GetResourceVersion() == w.parent.GetResourceVersion() && latest.GetDeletionTimestamp() == nil
}

// Remove public access first. Reobserve the target after each deletion.
func (w watch) withdraw(ctx context.Context, name, reason string) (string, string, bool) {
	for _, gvr := range []schema.GroupVersionResource{routes, receivers, secrets} {
		api := w.client.Resource(gvr).Namespace(namespace)
		child, err := api.Get(ctx, name, meta.GetOptions{})
		if missing(err) {
			continue
		}
		target := gvr.Resource + "/" + namespace + "/" + name
		if err != nil {
			return "", "get " + target + ": " + string(apierrors.ReasonForError(err)), false
		}
		if !meta.IsControlledBy(child, w.parent) {
			continue
		}
		if child.GetDeletionTimestamp() != nil {
			return "", reason, true
		}
		uid, rv := child.GetUID(), child.GetResourceVersion()
		if uid == "" || rv == "" {
			return "", "Incomplete identity on " + target, false
		}
		if !w.unchanged(ctx) {
			return "", "GitWatch changed or unavailable", false
		}
		err = api.Delete(ctx, name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
		if err != nil && !missing(err) {
			return "", "delete " + target + ": " + string(apierrors.ReasonForError(err)), false
		}
		return "", reason, true
	}
	return "", reason, false
}
