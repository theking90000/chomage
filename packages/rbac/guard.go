package rbac

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	admission "k8s.io/api/admission/v1"
	registration "k8s.io/api/admissionregistration/v1"
	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	strict "sigs.k8s.io/json"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

const guardName = "guard.rbac.chomage.dev"

// Webhook builds the exact matching contract. Its independent owner pins
// the serving CA, service, configuration and coverage on every API server.
func Webhook(namespaces []string, client registration.WebhookClientConfig) (registration.ValidatingWebhook, error) {
	var empty registration.ValidatingWebhook
	if len(namespaces) == 0 || len(client.CABundle) == 0 || client.Service == nil || client.URL != nil ||
		len(validation.IsDNS1123Label(client.Service.Namespace)) != 0 || len(validation.IsDNS1123Label(client.Service.Name)) != 0 {
		return empty, errors.New("missing pinned admission service")
	}
	for _, ns := range namespaces {
		if len(validation.IsDNS1123Label(ns)) != 0 {
			return empty, errors.New("invalid admission namespace")
		}
	}
	selected, _ := json.Marshal(namespaces)
	fail, equivalent, none, scope := registration.Fail, registration.Equivalent, registration.SideEffectClassNone, registration.NamespacedScope
	timeout := int32(5)
	return registration.ValidatingWebhook{
		Name: guardName, ClientConfig: client, AdmissionReviewVersions: []string{"v1"},
		FailurePolicy: &fail, MatchPolicy: &equivalent, SideEffects: &none, TimeoutSeconds: &timeout,
		Rules: []registration.RuleWithOperations{{
			Operations: []registration.OperationType{registration.Create, registration.Update, registration.Delete},
			Rule:       registration.Rule{APIGroups: []string{v1.GroupName}, APIVersions: []string{"v1"}, Resources: []string{"roles", "rolebindings"}, Scope: &scope},
		}},
		MatchConditions: []registration.MatchCondition{{Name: "protected-targets", Expression: "request.namespace in " + string(selected)}},
	}, nil
}

// Guard has its own read-only clients and authenticated evidence sources.
// Clients pins the API server leaf certificates in addition to CA verification.
type Guard struct {
	Targets     map[string]Boundary
	Environment resources.Environment
	Clients     []*x509.Certificate
}

func (g Guard) Server(address string, serving tls.Certificate, ca *x509.CertPool) (*http.Server, error) {
	if ca == nil || len(g.Clients) == 0 || len(g.Targets) == 0 || len(serving.Certificate) == 0 || serving.PrivateKey == nil {
		return nil, errors.New("missing mutual TLS boundary")
	}
	for name, b := range g.Targets {
		if name != b.Namespace || !b.valid() {
			return nil, errObserve
		}
	}
	return &http.Server{
		Addr: address, Handler: g, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 32 << 10,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{serving}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca},
	}, nil
}

func decodeStrict(raw []byte, out any) bool {
	if len(raw) == 0 || !utf8.Valid(raw) {
		return false
	}
	problems, err := strict.UnmarshalStrict(raw, out)
	return err == nil && len(problems) == 0
}

func (g Guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 ||
		!slices.ContainsFunc(g.Clients, func(cert *x509.Certificate) bool { return cert != nil && r.TLS.PeerCertificates[0].Equal(cert) }) {
		http.Error(w, "untrusted API server", http.StatusForbidden)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.Method != http.MethodPost {
		http.Error(w, "expected admission review", http.StatusBadRequest)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	var review admission.AdmissionReview
	if err != nil || !decodeStrict(raw, &review) || review.APIVersion != admission.SchemeGroupVersion.String() || review.Kind != "AdmissionReview" ||
		review.Response != nil || review.Request == nil || review.Request.UID == "" {
		http.Error(w, "invalid admission review", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	req := review.Request
	b, ok := g.Targets[req.Namespace]
	allowed := ok && b.valid() && b.Namespace == req.Namespace && b.admit(ctx, g.Environment, req) && ctx.Err() == nil
	response := &admission.AdmissionResponse{UID: req.UID, Allowed: allowed}
	if !allowed {
		response.Result = &metav1.Status{Code: http.StatusForbidden, Reason: metav1.StatusReasonForbidden, Message: "RBAC change denied by " + guardName}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(admission.AdmissionReview{TypeMeta: review.TypeMeta, Response: response})
}

type proposal struct {
	meta    metav1.ObjectMeta
	role    *v1.Role
	binding *v1.RoleBinding
}

func decodeObject(req *admission.AdmissionRequest, raw []byte) (proposal, bool) {
	var obj proposal
	var tm metav1.TypeMeta
	switch req.Resource.Resource {
	case "roles":
		obj.role = &v1.Role{}
		if req.Kind.Kind != "Role" || !decodeStrict(raw, obj.role) {
			return obj, false
		}
		obj.meta, tm = obj.role.ObjectMeta, obj.role.TypeMeta
	case "rolebindings":
		obj.binding = &v1.RoleBinding{}
		if req.Kind.Kind != "RoleBinding" || !decodeStrict(raw, obj.binding) {
			return obj, false
		}
		obj.meta, tm = obj.binding.ObjectMeta, obj.binding.TypeMeta
	default:
		return obj, false
	}
	return obj, tm.APIVersion == v1.SchemeGroupVersion.String() && tm.Kind == req.Kind.Kind && obj.meta.Name != "" &&
		obj.meta.Name == req.Name && obj.meta.Namespace == req.Namespace
}

func (b Boundary) protected(o proposal) bool {
	return b.reserved(o.meta.Name) || marked(o.meta) || (o.binding != nil && o.binding.RoleRef.Kind == "Role" && b.reserved(o.binding.RoleRef.Name))
}

func (d difference) deleteMatches(raw []byte, old metav1.ObjectMeta) bool {
	var opts metav1.DeleteOptions
	if !decodeStrict(raw, &opts) || (opts.Kind != "" && opts.Kind != "DeleteOptions") ||
		(opts.APIVersion != "" && opts.APIVersion != "v1" && opts.APIVersion != "meta.k8s.io/v1") ||
		opts.OrphanDependents != nil || opts.IgnoreStoreReadErrorWithClusterBreakingPotential != nil ||
		(opts.GracePeriodSeconds != nil && *opts.GracePeriodSeconds != 0) ||
		(len(opts.DryRun) > 0 && !slices.Equal(opts.DryRun, []string{metav1.DryRunAll})) ||
		opts.PropagationPolicy == nil || *opts.PropagationPolicy != metav1.DeletePropagationBackground {
		return false
	}
	p := opts.Preconditions
	return p != nil && p.UID != nil && p.ResourceVersion != nil && *p.UID == old.UID && *p.ResourceVersion == old.ResourceVersion &&
		d.UID == string(old.UID) && d.Version == old.ResourceVersion
}

func (b Boundary) admit(ctx context.Context, env resources.Environment, q *admission.AdmissionRequest) bool {
	if q.Resource.Group != v1.GroupName || q.Kind.Group != v1.GroupName || q.Kind.Version != "v1" || q.Resource.Version != "v1" ||
		q.SubResource != "" || q.RequestSubResource != "" || q.Name == "" || q.Namespace != b.Namespace || q.UserInfo.Username == "" || q.UserInfo.Username == "system:anonymous" {
		return false
	}
	if q.RequestKind != nil && (q.RequestKind.Group != q.Kind.Group || q.RequestKind.Kind != q.Kind.Kind) {
		return false
	}
	if q.RequestResource != nil && (q.RequestResource.Group != q.Resource.Group || q.RequestResource.Resource != q.Resource.Resource) {
		return false
	}
	actor := Identity{q.UserInfo.Username, q.UserInfo.UID}
	writer := b.Writer.identity()
	if actor.Username == writer.Username && actor != writer || actor.Username == b.Setup.Username && actor != b.Setup {
		return false
	}
	var obj proposal
	var ok bool
	verb := "create"
	switch q.Operation {
	case admission.Create:
		if len(q.OldObject.Raw) != 0 {
			return false
		}
		obj, ok = decodeObject(q, q.Object.Raw)
	case admission.Update:
		old, valid := decodeObject(q, q.OldObject.Raw)
		next, validNew := decodeObject(q, q.Object.Raw)
		return valid && validNew && actor != writer && !b.protected(old) && !b.protected(next)
	case admission.Delete:
		if len(q.Object.Raw) != 0 {
			return false
		}
		obj, ok = decodeObject(q, q.OldObject.Raw)
		verb = "delete"
	default:
		return false
	}
	if !ok {
		return false
	}
	if !b.protected(obj) {
		return actor != writer
	}
	if actor != writer && actor != b.Setup || !b.reserved(q.Name) {
		return false
	}
	diff, status, err := b.recheck(ctx, env, actor, q.Name)
	if err != nil || status.State != base.Pending || diff.Resource != q.Resource.Resource || diff.Verb != verb {
		return false
	}
	if verb == "delete" && !diff.deleteMatches(q.Options.Raw, obj.meta) {
		return false
	}
	if obj.role != nil {
		return diff.expected.matchesRole(obj.role)
	}
	return diff.expected.matchesBinding(obj.binding)
}
