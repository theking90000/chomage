package flux

import (
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
)

func TestOperatorDigestPolicy(t *testing.T) {
	env, err := cel.NewEnv(cel.OptionalTypes(), cel.Variable("object", cel.DynType), cel.Variable("oldObject", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(digestOnly)
	if issues.Err() != nil {
		t.Fatal(issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	type fields = map[string]any
	release := func(digest string) fields {
		return fields{"metadata": fields{"labels": fields{"owner": "bootstrap"}}, "spec": fields{
			"serviceAccountName": OperatorInstaller, "values": fields{"image": fields{"repository": "example.org/operator", "digest": digest}},
		}}
	}
	before := release(ProbeDigest)
	for _, change := range []string{"digest", "installer", "annotation", "repository", "extra", "invalid"} {
		after := release("sha256:" + strings.Repeat("a", 64))
		spec := after["spec"].(fields)
		image := spec["values"].(fields)["image"].(fields)
		switch change {
		case "installer":
			spec["serviceAccountName"] = "other"
		case "annotation":
			after["metadata"].(fields)["annotations"] = fields{"added": "true"}
		case "repository":
			image["repository"] = "another"
		case "extra":
			spec["suspend"] = true
		case "invalid":
			image["digest"] = "latest"
		}
		result, _, err := program.Eval(map[string]any{"object": after, "oldObject": before})
		if err != nil || result.Value() != (change == "digest") {
			t.Errorf("%s returned %v, %v", change, result, err)
		}
	}
}
