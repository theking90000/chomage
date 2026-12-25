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
	p := testPair(t, testProjection("data"))
	q := review(Identity{"writer", "uid"}, &p.role, nil)
	for _, trust := range []bool{false, true} {
		body := raw(admission.AdmissionReview{TypeMeta: metav1.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"}, Request: &q})
		req := httptest.NewRequest(http.MethodPost, "https://guard.invalid", bytes.NewReader(body.Raw))
		req.Header.Set("Content-Type", "application/json")
		cert := &x509.Certificate{Raw: []byte("api-server")}
		if trust {
			req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}, PeerCertificates: []*x509.Certificate{cert}}
		}
		g := Guard{Writer: Identity{"writer", "uid"}, Clients: []*x509.Certificate{cert}}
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
	p := testPair(t, testProjection("data"))
	g := Guard{Writer: writer}
	var current difference
	check := func(actor Identity, obj metav1.Object, opts *metav1.DeleteOptions, want bool) {
		t.Helper()
		q := review(actor, obj, opts)
		candidate, ok := g.check(&q)
		if got := ok && (!candidate.protected() || current.matches(&q, candidate)); got != want {
			t.Fatalf("%s %s by %s: got %v, want %v", q.Operation, q.Kind.Kind, actor.Username, got, want)
		}
	}
	live := observed{}
	next := func(desired inventory) {
		t.Helper()
		d, status := desired.compare(p.key(), live)
		if status.State != base.Pending {
			t.Fatal(status)
		}
		current = d
	}
	next(inventory{p.key(): p})
	check(writer, &p.role, nil, true)
	wrongNamespace := p.role.DeepCopy()
	wrongNamespace.Namespace = "another"
	check(writer, wrongNamespace, nil, false)
	check(other, &p.role, nil, false)
	check(Identity{"setup", "setup-uid"}, &p.role, nil, false)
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
	next(inventory{p.key(): p})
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
	next(inventory{})
	check(writer, old, &opts, true)
	check(Identity{"setup", "setup-uid"}, old, &opts, false)
	check(other, old, &opts, false)
	check(writer, old, &metav1.DeleteOptions{}, false)
	*opts.PropagationPolicy = metav1.DeletePropagationForeground
	check(writer, old, &opts, false)
	*opts.PropagationPolicy = metav1.DeletePropagationBackground
	*opts.Preconditions.ResourceVersion = "other"
	check(writer, old, &opts, false)
}

func TestForeignReference(t *testing.T) {
	p := testPair(t, testProjection("data"))
	o := observed{foreignRef: true}
	if _, s := (inventory{p.key(): p}).compare(p.key(), o); s.State != base.Blocked {
		t.Fatal("activated a dangling reference")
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
