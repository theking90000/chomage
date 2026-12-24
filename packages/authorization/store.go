package authorization

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/packages/cryptography"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	strict "sigs.k8s.io/json"
)

const apiVersion = "authorization.chomage.dev/v1"

type record struct {
	metav1.TypeMeta `json:",inline"`
	Metadata        metav1.ObjectMeta `json:"metadata"`
	Spec            policySpec        `json:"spec"`
	Status          *ledger           `json:"status,omitempty"`
}

// Store is bound to an independently protected authority collection. The
// configured identity must be exclusive, authenticated and rollback protected.
// Enable claims only after verifying durable storage and both update routes.
type Store struct {
	client           rest.Interface
	scope, namespace string
	uid              types.UID
	source           Source
	claims           bool
}

func NewStore(cfg *rest.Config, scope, namespace string, uid types.UID, source Source, durableClaims bool) (*Store, error) {
	if cfg == nil || !strings.HasPrefix(cfg.Host, "https://") || cfg.Insecure || !Identifier(scope) ||
		len(validation.IsDNS1123Label(namespace)) != 0 || (durableClaims && uid == "") {
		return nil, ErrEvidence
	}
	config := dynamic.ConfigFor(cfg)
	config.GroupVersion = nil
	config.ContentType, config.AcceptContentTypes = "application/json", "application/json"
	h, err := rest.HTTPClientFor(config)
	if err != nil {
		return nil, ErrEvidence
	}
	client := *h
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	rc, err := rest.UnversionedRESTClientForConfigAndClient(config, &client)
	if err != nil {
		return nil, ErrEvidence
	}
	return &Store{rc, scope, namespace, uid, source, durableClaims}, nil
}

// Snapshot retains exactly the conditional version observed by this client.
type Snapshot struct {
	policy *Policy
	record record
	store  *Store
}

func (s *Snapshot) Policy() *Policy { return s.policy }

func (s *Store) request(ctx context.Context, method string, body *record, subresource string) (*Snapshot, error) {
	path := []string{"/apis", apiVersion, "namespaces", s.namespace, "approvalsets"}
	if method != http.MethodPost {
		path = append(path, "current")
	}
	if subresource != "" {
		path = append(path, subresource)
	}
	req := s.client.Verb(method).AbsPath(path...).MaxRetries(0)
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, ErrEvidence
		}
		req.SetHeader("Content-Type", "application/json").Body(bytes.NewReader(raw))
	}
	bodyStream, err := req.Stream(ctx)
	if err != nil {
		return nil, ErrEvidence
	}
	defer bodyStream.Close()
	raw, err := io.ReadAll(io.LimitReader(bodyStream, (2<<20)+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(raw) > 2<<20 {
		return nil, ErrEvidence
	}
	var obj record
	problems, err := strict.UnmarshalStrict(raw, &obj)
	m := obj.Metadata
	if err != nil || len(problems) != 0 || obj.Kind != "ApprovalSet" || obj.APIVersion != apiVersion ||
		m.Namespace != s.namespace || m.Name != "current" || m.UID == "" || (s.uid != "" && m.UID != s.uid) ||
		m.ResourceVersion == "" || m.DeletionTimestamp != nil || len(m.OwnerReferences)+len(m.Finalizers) != 0 ||
		!obj.Status.valid(obj.Spec.Revision) {
		return nil, ErrEvidence
	}
	d, err := obj.Spec.decode()
	if err != nil {
		return nil, err
	}
	// Direct provenance comes from the independently pinned record and its
	// exclusive publisher, never from document fields.
	d.Publisher = s.source.Publisher
	p, err := s.source.VerifyPolicy(ctx, s.scope, d)
	if err != nil || p.set.Revision != obj.Spec.Revision {
		return nil, ErrEvidence
	}
	if body != nil && (obj.Spec != body.Spec || !reflect.DeepEqual(obj.Status, body.Status) ||
		m.ResourceVersion == body.Metadata.ResourceVersion || !maps.Equal(m.Labels, body.Metadata.Labels) || !maps.Equal(m.Annotations, body.Metadata.Annotations)) {
		return nil, ErrConflict
	}
	return &Snapshot{p, obj, s}, nil
}

func (s *Store) Read(ctx context.Context) (*Snapshot, error) {
	if s.uid == "" {
		return nil, ErrEvidence
	}
	return s.request(ctx, http.MethodGet, nil, "")
}

// Initialize is an explicit one-time operation. Pin the returned UID
// independently before constructing a store for normal use.
func (s *Store) Initialize(ctx context.Context, d Document) (types.UID, error) {
	if s.uid != "" || len(d.Bytes) > cryptography.MaxEnvelope {
		return "", ErrConflict
	}
	d.Bytes = bytes.Clone(d.Bytes)
	p, err := s.source.VerifyPolicy(ctx, s.scope, d)
	if err != nil || p.set.Revision != 1 {
		return "", ErrEvidence
	}
	obj := record{
		TypeMeta: metav1.TypeMeta{APIVersion: apiVersion, Kind: "ApprovalSet"},
		Metadata: metav1.ObjectMeta{Name: "current", Namespace: s.namespace},
		Spec:     policySpec{base64.StdEncoding.EncodeToString(d.Bytes), 1},
	}
	result, err := s.request(ctx, http.MethodPost, &obj, "")
	if err != nil {
		return "", err
	}
	return result.record.Metadata.UID, nil
}

// Activate compares with a reviewed predecessor and preserves the entire ledger.
func (s *Store) Activate(ctx context.Context, prior *Snapshot, d Document, reserved map[string]bool) (*Snapshot, error) {
	if prior == nil || prior.store != s || len(d.Bytes) > cryptography.MaxEnvelope {
		return nil, ErrConflict
	}
	d.Bytes = bytes.Clone(d.Bytes)
	p, err := s.source.VerifyPolicy(ctx, s.scope, d)
	if err != nil {
		return nil, err
	}
	current, err := s.Read(ctx)
	if err != nil {
		return nil, err
	}
	if current.policy.head == p.head {
		return current, nil
	}
	if current.record.Metadata.ResourceVersion != prior.record.Metadata.ResourceVersion || !current.policy.successor(p, reserved) {
		return nil, ErrConflict
	}
	obj := current.record
	obj.Spec = policySpec{base64.StdEncoding.EncodeToString(d.Bytes), p.set.Revision}
	return s.request(ctx, http.MethodPut, &obj, "")
}

// Claim returns nil only for this invocation's acknowledged insertion. Verify
// ordinary authority before calling, then recheck head, session, time and plan
// before dispatching once. No later read can substitute for this acknowledgement.
func (s *Store) Claim(ctx context.Context, current *Snapshot, source Source, d Document, r Review, w Window) error {
	if !s.claims || current == nil || current.store != s {
		return ErrClaim
	}
	id, err := source.VerifyConfirmation(ctx, current.policy, d, r, w)
	if err != nil {
		return err
	}
	obj := current.record
	obj.Status, err = obj.Status.insert(obj.Spec.Revision, id)
	if err != nil {
		return err
	}
	result, err := s.request(ctx, http.MethodPut, &obj, "status")
	if err != nil || result.policy.head != current.policy.head || ctx.Err() != nil {
		return ErrClaim
	}
	return nil
}
