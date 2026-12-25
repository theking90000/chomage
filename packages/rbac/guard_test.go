package rbac

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	admission "k8s.io/api/admission/v1"
	registration "k8s.io/api/admissionregistration/v1"
	authentication "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
)

func raw(obj any) runtime.RawExtension {
	b, _ := json.Marshal(obj)
	return runtime.RawExtension{Raw: b}
}

func review(actor Identity, obj metav1.Object, opts *metav1.DeleteOptions) admission.AdmissionRequest {
	kind, resource := "Role", "roles"
	switch o := obj.(type) {
	case *v1.RoleBinding:
		kind, resource = "RoleBinding", "rolebindings"
		o.TypeMeta = metav1.TypeMeta{APIVersion: v1.SchemeGroupVersion.String(), Kind: kind}
	case *v1.Role:
		o.TypeMeta = metav1.TypeMeta{APIVersion: v1.SchemeGroupVersion.String(), Kind: kind}
	}
	dry := true
	q := admission.AdmissionRequest{UID: "invocation", Operation: admission.Create, Name: obj.GetName(), Namespace: obj.GetNamespace(), DryRun: &dry,
		Kind:     metav1.GroupVersionKind{Group: v1.GroupName, Version: "v1", Kind: kind},
		Resource: metav1.GroupVersionResource{Group: v1.GroupName, Version: "v1", Resource: resource},
		UserInfo: authentication.UserInfo{Username: actor.Username, UID: actor.UID}}
	if opts != nil {
		q.Operation = admission.Delete
		q.OldObject = raw(obj)
		q.Options = raw(opts)
	} else {
		q.Object = raw(obj)
	}
	return q
}

func TestAdmissionFailsClosed(t *testing.T) {
	p, _ := target.compile()
	q := review(Identity{"writer", "uid"}, &p.role, nil)
	for _, trust := range []bool{false, true} {
		body := raw(admission.AdmissionReview{TypeMeta: metav1.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"}, Request: &q})
		req := httptest.NewRequest(http.MethodPost, "https://guard.invalid", bytes.NewReader(body.Raw))
		req.Header.Set("Content-Type", "application/json")
		cert := &x509.Certificate{Raw: []byte("api-server")}
		if trust {
			req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}, PeerCertificates: []*x509.Certificate{cert}}
		}
		g := Guard{Clients: []*x509.Certificate{cert}}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if !trust {
			if w.Code != http.StatusForbidden {
				t.Fatal("unauthenticated review")
			}
			continue
		}
		var reply admission.AdmissionReview
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Response == nil || reply.Response.UID != q.UID || reply.Response.Allowed {
			t.Fatal("admitted without independent evidence")
		}
	}
}

func TestAdmission(t *testing.T) {
	writer := Identity{"writer", "uid"}
	other := Identity{"other", "foreign"}
	p, _ := target.compile()
	b := plan{writer: writer, setup: Identity{"setup", "setup-uid"}, changes: map[string]difference{}}
	check := func(actor Identity, obj metav1.Object, opts *metav1.DeleteOptions, want bool) {
		t.Helper()
		q := review(actor, obj, opts)
		if got := b.allows(&q); got != want {
			t.Fatalf("%s %s by %s: got %v, want %v", q.Operation, q.Kind.Kind, actor.Username, got, want)
		}
	}
	live := observed{}
	next := func(retire bool) {
		t.Helper()
		d, status := live.compare(intent{p, retire})
		if status.State != base.Pending {
			t.Fatal(status)
		}
		b.changes[generated] = d
	}
	next(false)
	check(writer, &p.role, nil, true)
	check(other, &p.role, nil, false)
	check(b.setup, &p.role, nil, false)
	check(Identity{writer.Username, "new"}, &p.role, nil, false)
	check(writer, &p.binding, nil, false)
	altered := p.role.DeepCopy()
	altered.Rules[0].Verbs = []string{"get", "list"}
	check(writer, altered, nil, false)
	altered = p.role.DeepCopy()
	altered.Annotations[descriptor] += " "
	check(writer, altered, nil, false)
	unrelated := &v1.Role{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "data"}}
	check(other, unrelated, nil, true)
	check(writer, unrelated, nil, false)
	live.role = p.role.DeepCopy()
	next(false)
	check(writer, &p.binding, nil, true)
	extra := p.binding.DeepCopy()
	extra.Subjects = append(extra.Subjects, extra.Subjects[0])
	check(writer, extra, nil, false)
	extra = p.binding.DeepCopy()
	extra.RoleRef.Kind = "ClusterRole"
	check(writer, extra, nil, false)
	extra = p.binding.DeepCopy()
	extra.Name = "foreign"
	check(other, extra, nil, false)
	old := p.binding.DeepCopy()
	old.UID, old.ResourceVersion = "binding", "2"
	live.binding = old
	opts := difference{UID: string(old.UID), Version: old.ResourceVersion}.deletion()
	check(writer, old, &opts, false)
	next(true)
	check(writer, old, &opts, true)
	check(b.setup, old, &opts, true)
	check(other, old, &opts, false)
	check(writer, old, &metav1.DeleteOptions{}, false)
	*opts.PropagationPolicy = metav1.DeletePropagationForeground
	check(writer, old, &opts, false)
	*opts.PropagationPolicy = metav1.DeletePropagationBackground
	*opts.Preconditions.ResourceVersion = "other"
	check(writer, old, &opts, false)
}

func TestForeignReference(t *testing.T) {
	p, _ := target.compile()
	o := observed{foreignRef: true}
	if _, s := o.compare(intent{pair: p}); s.State != base.Blocked {
		t.Fatal("activated a dangling reference")
	}
}

func TestSetup(t *testing.T) {
	writer := Account{"control", "writer", "uid"}
	guard := Account{"control", "guard", "guard-uid"}
	b := plan{writer: writer.identity(), setup: Identity{"setup", "setup-uid"}, reservations: []string{"guard-read"}}
	i := Infrastructure{Name: writerRole, Owner: "owner", NamespaceUID: "ns-42", Account: writer, Rules: WriterRules(), Authority: auth.Allowed}
	p, ok := i.compile("data", "ns-42", writer, guard)
	if !ok {
		t.Fatal("writer declaration")
	}
	d, _ := observed{}.compare(intent{pair: p})
	if b.mayManage(b.writer, d.Name, d.Verb) || !b.mayManage(b.setup, d.Name, d.Verb) || d.protected(false, true) || !d.protected(true, false) {
		t.Fatal("invalid writer delegation")
	}
	d.Name = "guard-read"
	if !d.protected(false, true) || d.protected(false, false) {
		t.Fatal("expected isolated setup only")
	}
}

func TestWebhookScope(t *testing.T) {
	client := registration.WebhookClientConfig{CABundle: []byte("test"), Service: &registration.ServiceReference{Namespace: "control", Name: "guard"}}
	w, err := Webhook([]string{"data"}, client)
	if err != nil || *w.FailurePolicy != registration.Fail || *w.MatchPolicy != registration.Equivalent ||
		*w.SideEffects != registration.SideEffectClassNone || *w.TimeoutSeconds != 5 ||
		w.MatchConditions[0].Expression != "request.namespace in [\"data\"]" || w.NamespaceSelector != nil || w.ObjectSelector != nil {
		t.Fatal("incomplete webhook coverage")
	}
}
