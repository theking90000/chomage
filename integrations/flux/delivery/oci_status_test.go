package delivery

import "testing"

func TestOCIHelmRepositoryStatusDefaults(t *testing.T) {
	for _, tc := range []struct {
		status  any
		current bool
	}{
		{nil, true}, {obj{}, true}, {obj{"observedGeneration": float64(-1)}, true},
		{obj{"observedGeneration": float64(1)}, false}, {obj{"observedGeneration": "-1"}, false},
		{obj{"observedGeneration": float64(-1), "conditions": []any{}}, false},
		{obj{"artifact": obj{}}, false}, {"unknown", false},
	} {
		live := obj{"spec": obj{"type": "oci"}, "status": tc.status}
		if current(live, "HelmRepository", "") != tc.current {
			t.Fatal("unexpected OCI result", tc.status)
		}
		live["spec"] = obj{"type": "default"}
		if current(live, "HelmRepository", "") {
			t.Fatal("unobserved HTTPS index")
		}
	}
}
