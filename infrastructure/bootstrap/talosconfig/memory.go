package talosconfig

import (
	"errors"
	"reflect"
)

// WithControlPlaneRequests adds only the three missing request maps to an
// existing machine. Do not replace custom resources or modify other fields.
func WithControlPlaneRequests(raw []byte, hostname string) ([]byte, error) {
	before, err := configDocuments(raw)
	if err != nil || text(before[""], "machine", "type") != "controlplane" || text(before["HostnameConfig"], "hostname") != hostname {
		return nil, errVerify
	}
	docs := documents(raw)
	for _, doc := range docs {
		id := documentID(doc)
		requests, ok := controlPlaneRequests[id]
		if !ok {
			continue
		}
		want := object{"requests": requests}
		if current := doc["resources"]; current != nil && !reflect.DeepEqual(current, want) {
			return nil, errors.New("custom Talos control plane resources, refusing to overwrite")
		}
		doc["resources"] = want
		before[id]["resources"] = want
	}
	out, err := encode(docs)
	if err != nil {
		return nil, err
	}
	after, err := configDocuments(out)
	if err != nil || !reflect.DeepEqual(before, after) {
		clear(out)
		return nil, errVerify
	}
	for id, requests := range controlPlaneRequests {
		if !reflect.DeepEqual(after[id]["resources"], object{"requests": requests}) {
			clear(out)
			return nil, errVerify
		}
	}
	return out, nil
}
