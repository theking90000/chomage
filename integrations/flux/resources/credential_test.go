package resources

import (
	"strings"
	"testing"

	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestCredentialAdmission(t *testing.T) {
	type fields = kubernetes.Fields
	objects := CredentialPolicies("instance")
	program := admissionProgram(t, objects[0].Fields["spec"].(fields)["validations"].([]fields)[0]["expression"].(string))
	pod := func(gated bool, image string) fields {
		spec := fields{"serviceAccountName": "default", "automountServiceAccountToken": false,
			"containers": []any{fields{"name": "consumer", "image": "registry.example.org/product/consumer@sha256:" + strings.Repeat(image, 64), "volumeMounts": []any{fields{"readOnly": true}}}},
			"volumes":    []any{fields{"secret": fields{"secretName": "payload-revision"}}}}
		if gated {
			spec["schedulingGates"] = []any{fields{"name": CredentialGate}}
		}
		return fields{"metadata": fields{"name": "consumer"}, "spec": spec}
	}
	check := func(description, user, op, kind, sub string, old, next fields, allowed bool) {
		t.Helper()
		req := fields{"userInfo": fields{"username": user, "groups": []string{"system:masters"}}, "operation": op, "resource": fields{"resource": kind}, "subResource": sub}
		result, _, err := program.Eval(fields{"request": req, "object": next, "oldObject": old})
		if err != nil || result.Value() != allowed {
			t.Errorf("%s: %v %v", description, result, err)
		}
	}
	before := pod(true, "a")
	check("gated", "admin", "CREATE", "pods", "", nil, before, true)
	check("installer", "system:serviceaccount:chomage-apps:unapproved", "CREATE", "pods", "", nil, before, false)
	check("skip verification", "admin", "CREATE", "pods", "", nil, pod(false, "a"), false)
	check("activate", "admin", "UPDATE", "pods", "", before, pod(false, "a"), true)
	check("image substitution", "admin", "UPDATE", "pods", "", before, pod(false, "b"), false)
	check("connect", "admin", "CONNECT", "pods", "exec", nil, before, false)
	check("ephemeral container", "admin", "UPDATE", "pods", "ephemeralcontainers", before, pod(false, "a"), false)
	sibling := pod(true, "a")
	sibling["metadata"].(fields)["name"] = "sibling"
	check("sibling", "admin", "CREATE", "pods", "", nil, sibling, false)
	for _, key := range []string{"nodeName", "initContainers", "ephemeralContainers"} {
		changed := pod(true, "a")
		changed["spec"].(fields)[key] = "injected"
		check(key, "admin", "CREATE", "pods", "", nil, changed, false)
	}
	secret := fields{"metadata": fields{"name": "payload-check"}, "immutable": true, "type": "Opaque"}
	check("projection", "admin", "CREATE", "secrets", "", nil, secret, true)
	check("mutable", "admin", "UPDATE", "secrets", "", secret, secret, false)
	secret["immutable"] = false
	check("probe", "admin", "CREATE", "secrets", "", nil, secret, false)
}
