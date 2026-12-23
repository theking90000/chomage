package resources

import (
	"github.com/theking90000/chomage/integrations/kubernetes"
	"testing"
)

func TestRuntimeReleaseAdmission(t *testing.T) {
	type fields = kubernetes.Fields
	for prefix, objects := range map[string][]kubernetes.Object{RuntimeGrantPrefix: RuntimePolicies("test-instance"), ReadPrefix: delegatedPolicies("test-instance")} {
		program := admissionProgram(t, objects[0].Fields["spec"].(fields)["validations"].([]fields)[0]["expression"].(string))
		release := func(name, owner, chart string) fields {
			return fields{"metadata": fields{"name": name, "ownerReferences": []any{fields{"uid": owner}}}, "spec": fields{"chart": chart}}
		}
		before := release("example", "original", "selected")
		params := fields{"metadata": fields{"name": prefix + "example"}}
		for _, tc := range []struct {
			reason string
			old    any
			object fields
			want   bool
		}{
			{"metadata only", before, release("example", "original", "selected"), true},
			{"new package", before, release("example", "original", "different"), false},
			{"replacement", before, release("example", "new", "selected"), false},
			{"recreate", nil, release("example", "new", "selected"), false},
			{"unrelated release", nil, release("other", "another", "different"), true},
		} {
			tc.object["metadata"].(fields)["finalizers"] = []any{"finalizers.fluxcd.io"}
			value, _, err := program.Eval(fields{"params": params, "object": tc.object, "oldObject": tc.old})
			if err != nil || value.Value() != tc.want {
				t.Error(tc.reason, value, err)
			}
		}
	}
}
