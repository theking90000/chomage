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

func (f *fixture) review(t *testing.T, actor Identity, obj metav1.Object, opts *metav1.DeleteOptions, trust, want bool) {
	t.Helper()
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
	body := raw(admission.AdmissionReview{TypeMeta: metav1.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"}, Request: &q})
	req := httptest.NewRequest(http.MethodPost, "https://guard.invalid", bytes.NewReader(body.Raw))
	req.Header.Set("Content-Type", "application/json")
	cert := &x509.Certificate{Raw: []byte("api-server")}
	if trust {
		req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}, PeerCertificates: []*x509.Certificate{cert}}
	}
	g := Guard{Targets: map[string]Boundary{"data": f.b}, Clients: []*x509.Certificate{cert}}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if !trust {
		if w.Code != http.StatusForbidden {
			t.Fatal("unauthenticated review")
		}
		return
	}
	var reply admission.AdmissionReview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Response == nil || reply.Response.UID != q.UID || reply.Response.Allowed != want {
		t.Fatalf("unexpected admission for %s %s, expected %v, status %d", q.Operation, kind, want, w.Code)
	}
}

func TestAdmission(t *testing.T) {
	f := setup(t)
	writer := f.b.Writer.identity()
	other := Identity{"other", "foreign"}
	p, _ := target.compile()
	f.review(t, writer, &p.role, nil, false, false)
	f.review(t, writer, &p.role, nil, true, true)
	f.review(t, other, &p.role, nil, true, false)
	f.review(t, f.b.Setup, &p.role, nil, true, false)
	f.review(t, Identity{writer.Username, "new"}, &p.role, nil, true, false)
	f.review(t, writer, &p.binding, nil, true, false)
	altered := p.role.DeepCopy()
	altered.Rules[0].Verbs = []string{"get", "list"}
	f.review(t, writer, altered, nil, true, false)
	altered = p.role.DeepCopy()
	altered.Annotations[descriptor] += " "
	f.review(t, writer, altered, nil, true, false)
	unrelated := &v1.Role{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "data"}}
	f.review(t, other, unrelated, nil, true, true)
	f.review(t, writer, unrelated, nil, true, false)
	f.pass(t, writer, base.Pending)
	f.review(t, writer, &p.binding, nil, true, true)
	extra := p.binding.DeepCopy()
	extra.Subjects = append(extra.Subjects, extra.Subjects[0])
	f.review(t, writer, extra, nil, true, false)
	extra = p.binding.DeepCopy()
	extra.RoleRef.Kind = "ClusterRole"
	f.review(t, writer, extra, nil, true, false)
	extra = p.binding.DeepCopy()
	extra.Name = "foreign"
	f.review(t, other, extra, nil, true, false)
	f.pass(t, writer, base.Pending)
	old, err := f.b.API.RoleBindings("data").Get(t.Context(), generated, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	opts := difference{Change: Change{UID: string(old.UID), Version: old.ResourceVersion}}.deletion()
	f.review(t, writer, old, &opts, true, false)
	f.s.Requests = nil
	f.s.Withdrawals = []Withdrawal{{Right: target, AllPaths: true}}
	f.review(t, writer, old, &opts, true, true)
	f.review(t, f.b.Setup, old, &opts, true, true)
	f.review(t, other, old, &opts, true, false)
	f.review(t, writer, old, &metav1.DeleteOptions{}, true, false)
	*opts.PropagationPolicy = metav1.DeletePropagationForeground
	f.review(t, writer, old, &opts, true, false)
	*opts.PropagationPolicy = metav1.DeletePropagationBackground
	*opts.Preconditions.ResourceVersion = "other"
	f.review(t, writer, old, &opts, true, false)
	if len(f.writes) != 2 {
		t.Fatal("admission had side effects")
	}
}

func TestForeignReference(t *testing.T) {
	f := setup(t)
	p, _ := target.compile()
	p.binding.Name = "foreign"
	p.binding.UID = "old"
	p.binding.ResourceVersion = "1"
	if err := f.api.Tracker().Create(v1.SchemeGroupVersion.WithResource("rolebindings"), &p.binding, "data"); err != nil {
		t.Fatal(err)
	}
	f.pass(t, f.b.Writer.identity(), base.Blocked)
	f.review(t, f.b.Writer.identity(), &p.role, nil, true, false)
	if len(f.writes) != 0 {
		t.Fatal("activated a dangling reference")
	}
}

func TestGuardSetup(t *testing.T) {
	f := setup(t)
	writer := f.b.Writer.identity()
	i := Infrastructure{Name: writerRole, Owner: "owner", NamespaceUID: f.b.NamespaceUID, Account: f.b.Writer, Rules: WriterRules(), Authority: auth.Allowed}
	f.s.Infrastructure = []Infrastructure{i}
	p, ok := i.compile(f.b)
	if !ok {
		t.Fatal("writer declaration")
	}
	f.review(t, writer, &p.role, nil, true, false)
	f.review(t, f.b.Setup, &p.role, nil, true, true)
	f.s.Guarded = auth.Unknown
	f.s.Isolated = auth.Allowed
	f.review(t, f.b.Setup, &p.role, nil, true, false)
	if len(f.writes) != 0 {
		t.Fatal("guard mutated RBAC")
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
