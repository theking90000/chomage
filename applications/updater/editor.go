package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
)

type editorClient struct {
	http  *http.Client
	token string
}

// Bootstrap grants the updater read access to the editor's public CA only.
// Refresh both the CA and the projected, audience-specific token on every
// transaction. Redirects must never receive the token.
func (c controller) publish(ctx context.Context, policy *object, t target, approved *core.ConfigMap, result observation) observation {
	var cm core.ConfigMap
	key := client.ObjectKey{Namespace: coreapi.EditorNamespace, Name: "chomage-editor-tls"}
	pool := x509.NewCertPool()
	err := c.live.Get(ctx, key, &cm)
	if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) || cm.DeletionTimestamp != nil {
		return result.with("False", "EditorUnavailable", "Automatic publication needs the editor. Check its installation and access to its public CA")
	}
	if err != nil || !pool.AppendCertsFromPEM([]byte(cm.Data["ca.crt"])) {
		return result.with("Unknown", "EditorUnavailable", "Could not verify the editor's public CA")
	}
	token, err := os.ReadFile("/var/run/chomage-editor/token")
	if err != nil || len(token) == 0 {
		return result.with("Unknown", "EditorUnavailable", "Check the updater's projected editor token")
	}
	defer clear(token)
	h := &http.Client{
		Timeout:       160 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer h.CloseIdleConnections()
	api := editorClient{http: h, token: string(token)}
	return api.update(ctx, result, func() bool {
		// A rollout can fail, or the policy can be removed, during preview.
		for _, previous := range append([]*object{policy, t.registry, t.app}, t.images...) {
			if !c.unchanged(ctx, previous) {
				return false
			}
		}
		var current core.ConfigMap
		return c.live.Get(ctx, client.ObjectKeyFromObject(approved), &current) == nil &&
			current.UID == approved.UID && current.ResourceVersion == approved.ResourceVersion
	}, policy, t.registry, t.app)
}

func (c controller) unchanged(ctx context.Context, previous *object) bool {
	now := &object{}
	now.SetGroupVersionKind(previous.GroupVersionKind())
	return previous.GetUID() != "" && previous.GetResourceVersion() != "" &&
		c.live.Get(ctx, client.ObjectKeyFromObject(previous), now) == nil &&
		now.GetUID() == previous.GetUID() && now.GetResourceVersion() == previous.GetResourceVersion()
}

func (e editorClient) request(ctx context.Context, path string, body any, response any) int {
	method := http.MethodGet
	var data io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0
		}
		method, data = http.MethodPost, bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://chomage-editor.chomage-editor.svc/v1/"+path, data)
	if err != nil {
		return 0
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.http.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		decoder := json.NewDecoder(io.LimitReader(resp.Body, 4*resources.MaxBundle))
		decoder.UseNumber()
		if decoder.Decode(response) != nil {
			return 0
		}
	}
	return resp.StatusCode
}

type transaction struct {
	Base       string                   `json:"baseRevision"`
	Operations []transactions.Operation `json:"operations"`
	Approval   string                   `json:"approval,omitempty"`
}

func matches(declaration fields, obj *object) bool {
	live, _ := obj.Object["spec"].(fields)
	if obj.GetAPIVersion() == distribution.APIVersion("UpdatePolicy") && obj.GetKind() == "UpdatePolicy" {
		// Kubernetes treats the targets as a set. Compare the remaining
		// fields verbatim even if the API server reordered that set.
		declaration, live = maps.Clone(declaration), maps.Clone(live)
		for _, spec := range []fields{declaration, live} {
			names, ok, err := unstructured.NestedStringSlice(spec, "applications")
			if !ok || err != nil {
				return false
			}
			slices.Sort(names)
			spec["applications"] = names
		}
	}
	// Editor JSON preserves numbers as json.Number, Kubernetes uses int64.
	want, err := json.Marshal(live)
	got, encodeErr := json.Marshal(declaration)
	return declaration != nil && err == nil && encodeErr == nil && bytes.Equal(want, got)
}

// Read all visible declarations at one revision. A stale policy or pin never
// authorizes an edit against newer Git intent, including after a lost response.
func (e editorClient) update(ctx context.Context, result observation, current func() bool, policy, registry, app *object) observation {
	var snapshot struct {
		Revision  string
		Resources []resources.Resource[fields]
	}
	denied := result.with("False", "EditorDenied", "Check the updater's editor grants and bootstrap permissions")
	wait := result.with("Unknown", "WaitingForGit", "Rechecking Git and Flux after a change to the declarations")
	mismatch := result.with("False", "PreviewMismatch", "Editor preview differs from the intended pin change. Inspect the declarations")
	code := e.request(ctx, "resources", nil, &snapshot)
	if code == http.StatusForbidden {
		return denied
	}
	if code != http.StatusOK || snapshot.Revision == "" {
		return result.with("Unknown", "EditorUnavailable", "Could not read main through the editor. Check editor health and Git access")
	}
	declarations := map[resources.ResourceID]resources.Resource[fields]{}
	for _, item := range snapshot.Resources {
		declarations[item.ID()] = item
	}
	// Match the entire policy, including its targets and mode, so revocation in Git
	// takes effect even before Flux syncs it or bootstrap withdraws the grant.
	for _, o := range []*object{policy, registry, app} {
		id := resources.ResourceID{Group: o.GroupVersionKind().Group, Kind: o.GetKind(), Name: o.GetName()}
		item := declarations[id]
		if item.APIVersion != o.GetAPIVersion() || !matches(item.Spec, o) {
			return wait
		}
	}
	patch := fields{"version": result.AvailableVersion, "digest": result.AvailableDigest}
	op := transactions.Operation{Group: coreapi.Group, Kind: "Application", Name: result.Name, Op: "patch", Patch: patch}
	before := declarations[op.Identity()].Spec
	after := maps.Clone(before)
	maps.Copy(after, patch)
	tx := transaction{Base: snapshot.Revision, Operations: []transactions.Operation{op}}
	var preview struct {
		BaseRevision, Approval string
		Changes                []struct {
			resources.ResourceID
			Before, After fields
		}
	}
	switch e.request(ctx, "transactions/preview", tx, &preview) {
	case 0, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return result.with("Unknown", "EditorUnavailable", "Could not obtain a preview from the editor. Check editor health")
	case http.StatusForbidden:
		return denied
	case http.StatusConflict:
		return wait
	case http.StatusOK:
	default:
		return result.with("False", "PreviewFailed", "Editor preview failed. Check the declarations and editor health")
	}
	if preview.BaseRevision != tx.Base || preview.Approval == "" || len(preview.Changes) != 1 {
		return mismatch
	}
	change := preview.Changes[0]
	if change.ResourceID != op.Identity() || !reflect.DeepEqual(before, change.Before) || !reflect.DeepEqual(after, change.After) {
		return mismatch
	}
	if !current() {
		return result.with("Unknown", "ObservationChanged", "Could not verify unchanged inputs after preview. Rechecking before publication")
	}
	tx.Approval = preview.Approval
	var receipt struct {
		Revision string
		Changed  bool
	}
	switch e.request(ctx, "transactions", tx, &receipt) {
	case http.StatusForbidden:
		return denied
	case http.StatusConflict:
		return wait
	case http.StatusOK:
		if receipt.Changed && receipt.Revision != "" && receipt.Revision != tx.Base {
			return result.with("True", "Published", "Published to Git. Check Application readiness for deployment")
		}
	}
	return result.with("Unknown", "PublicationUnconfirmed", "Check remote main before retrying. The editor may have published the pin")
}
