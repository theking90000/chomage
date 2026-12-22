package observe

import (
	"context"
	"encoding/json"
	"net/url"
	"unicode/utf8"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kjson "sigs.k8s.io/json"

	"github.com/theking90000/chomage/infrastructure/internal/clients"
)

// Each request keeps the reader's response limit. Only a complete snapshot
// can establish absence. On expiry or failure, discard all pages and let
// the caller report the failed observation, never resume from an error token.
func list[T any](ctx context.Context, r reader, path, version, kind string, decode func([]byte, any) error) ([]T, bool) {
	u, err := url.ParseRequestURI(path)
	if err != nil {
		return nil, false
	}
	query := u.Query()
	query.Set("limit", "100")
	seen := map[string]bool{}
	var revision string
	var items []T
	for ctx.Err() == nil {
		u.RawQuery = query.Encode()
		raw, err := r.kube(ctx, u.RequestURI())
		if err != nil || !utf8.Valid(raw) {
			return nil, false
		}
		// Check the envelope separately. Arbitrary Pod metadata can contain
		// case-sensitive map keys that the identity decoder would fold.
		var page struct {
			metav1.TypeMeta `json:",inline"`
			Metadata        metav1.ListMeta `json:"metadata"`
			Items           json.RawMessage `json:"items"`
		}
		problems, err := kjson.UnmarshalStrict(raw, &page)
		if err != nil || len(problems) != 0 || page.APIVersion != version || page.Kind != kind {
			return nil, false
		}
		meta := page.Metadata
		if meta.ShardInfo != nil || revision != "" && meta.ResourceVersion != revision {
			return nil, false
		}
		var batch []T
		if decode(page.Items, &batch) != nil || batch == nil {
			return nil, false
		}
		items = append(items, batch...)
		if meta.Continue == "" {
			if meta.RemainingItemCount != nil && *meta.RemainingItemCount != 0 {
				return nil, false
			}
			return items, true
		}
		if meta.ResourceVersion == "" || seen[meta.Continue] {
			return nil, false
		}
		seen[meta.Continue] = true
		revision = meta.ResourceVersion
		query.Set("continue", meta.Continue)
	}
	return nil, false
}

// Node identity and replacement decisions also require unambiguous fields
// within each item, including names that differ only by case.
func decodeEvidence(raw []byte, target any) error {
	if !clients.Decode(raw, target) {
		return errShape
	}
	return nil
}

func nodeList(ctx context.Context, r reader) ([]node, bool) {
	return list[node](ctx, r, "/api/v1/nodes", "v1", "NodeList", decodeEvidence)
}

func podList(ctx context.Context, r reader) ([]pod, bool) {
	pods, ok := list[pod](ctx, r, "/api/v1/pods", "v1", "PodList", json.Unmarshal)
	if !ok {
		return nil, false
	}
	// A Pod can contribute to the snapshot's memory total only once.
	seen := make(map[string]bool, len(pods))
	for _, p := range pods {
		key := p.Metadata.Namespace + "/" + p.Metadata.Name
		if p.Metadata.Namespace == "" || p.Metadata.Name == "" || seen[key] {
			return nil, false
		}
		seen[key] = true
	}
	return pods, true
}
