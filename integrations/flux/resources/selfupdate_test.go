package resources

import (
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/theking90000/chomage/configuration/intent"
)

func TestPlatformDigestPolicy(t *testing.T) {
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
			"url": "oci://example.org/releases/chomage", "ref": fields{"digest": digest},
		}}
	}
	before := release(ProbeDigest)
	for _, change := range []string{"digest", "tag", "annotation", "repository", "extra", "invalid"} {
		after := release("sha256:" + strings.Repeat("a", 64))
		spec := after["spec"].(fields)
		ref := spec["ref"].(fields)
		switch change {
		case "tag":
			ref["tag"] = "latest"
		case "annotation":
			after["metadata"].(fields)["annotations"] = fields{"added": "true"}
		case "repository":
			spec["url"] = "oci://another"
		case "extra":
			spec["suspend"] = true
		case "invalid":
			ref["digest"] = "latest"
		}
		result, _, err := program.Eval(map[string]any{"object": after, "oldObject": before})
		if err != nil || result.Value() != (change == "digest") {
			t.Errorf("%s returned %v, %v", change, result, err)
		}
	}
}

func TestLocalApplicationPolicy(t *testing.T) {
	env, err := cel.NewEnv(cel.Variable("object", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(localApplication)
	if issues.Err() != nil {
		t.Fatal(issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	type fields = map[string]any
	for _, change := range []string{"local", "releaseName", "serviceAccountName", "kubeConfig", "storageNamespace", "targetNamespace", "chartRef", "source"} {
		source := fields{"kind": "HelmRepository"}
		ns := intent.ApplicationNamespace("console")
		spec := fields{"releaseName": "console", "serviceAccountName": ns, "storageNamespace": ns, "targetNamespace": ns, "chart": fields{"spec": fields{"sourceRef": source}}}
		switch change {
		case "local":
		case "source":
			source["namespace"] = Editor
		default:
			spec[change] = "other"
		}
		result, _, err := program.Eval(fields{"object": fields{"metadata": fields{"name": "console"}, "spec": spec}})
		if err != nil || result.Value() != (change == "local") {
			t.Errorf("%s returned %v, %v", change, result, err)
		}
	}
}
