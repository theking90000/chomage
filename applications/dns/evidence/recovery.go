package evidence

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

const endpointAPI = "externaldns.k8s.io/v1alpha1"

type endpointList struct {
	APIVersion, Kind string
	Metadata         struct {
		ResourceVersion, Continue string
		RemainingItemCount        int64
	}
	Items []struct {
		APIVersion, Kind string
		Metadata         struct {
			Namespace, Name, UID, ResourceVersion string
			DeletionTimestamp                     *string
		}
		Spec json.RawMessage
	}
}

// CheckSource compares a fresh, unfiltered namespaced DNSEndpointList with
// independently reconstructed intent. Never infer withdrawal during recovery.
// The caller must separately verify provider state and live writer authority.
func (z Zone) CheckSource(expected []Set, list []byte) error {
	wanted, err := z.Index(expected)
	if err != nil {
		return err
	}
	var observed endpointList
	if json.Unmarshal(list, &observed) != nil || observed.APIVersion != endpointAPI || observed.Kind != "DNSEndpointList" ||
		observed.Metadata.ResourceVersion == "" || observed.Metadata.Continue != "" || observed.Metadata.RemainingItemCount != 0 ||
		len(observed.Items) != len(wanted) {
		return errors.New("incomplete or unexpected DNSEndpoint inventory")
	}
	uids := make(map[string]bool)
	for _, item := range observed.Items {
		m := item.Metadata
		set, ok := wanted[m.Name]
		if !ok || len(set.Targets) == 0 || item.APIVersion != endpointAPI || item.Kind != "DNSEndpoint" ||
			m.Namespace != z.Namespace() || m.DeletionTimestamp != nil || m.UID == "" || uids[m.UID] || m.ResourceVersion == "" {
			return errors.New("missing, retiring or unexpected source identity")
		}

		// Reject extra endpoints and overrides such as labels, TTL, set
		// identifiers or provider-specific fields in the writer's source.
		var spec struct{ Endpoints []Set }
		decoder := json.NewDecoder(bytes.NewReader(item.Spec))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&spec) != nil || len(spec.Endpoints) != 1 {
			return errors.New("unexpected or empty DNSEndpoint spec")
		}
		actual := spec.Endpoints[0]
		if actual.Domain != set.Domain || actual.Type != set.Type || !slices.Equal(actual.Targets, set.Targets) {
			return errors.New("DNSEndpoint differs from the reconstructed union")
		}
		uids[m.UID] = true
		delete(wanted, m.Name)
	}
	return nil
}
