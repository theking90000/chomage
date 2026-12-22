package resources

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/theking90000/chomage/applications/core/api"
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
	env, err := cel.NewEnv(cel.Variable("object", cel.DynType), cel.Variable("params", cel.DynType), cel.Variable("variables", cel.DynType))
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
	for _, change := range []string{"private", "public", "releaseName", "serviceAccountName", "kubeConfig", "storageNamespace", "targetNamespace", "chartRef", "url", "sourceRef", "proxySecretRef", "secretRef", "path", "ref", "credential"} {
		source := fields{"url": "oci://example.org/team/http", "ref": fields{"tag": "1.0.0"}, "secretRef": fields{"name": coreapi.ChartSecret("packages")}}
		data := fields{"packages": "example.org/team", "packages.credential": "pull"}
		ns := coreapi.ApplicationNamespace("console")
		spec := fields{"releaseName": "console", "serviceAccountName": ns, "storageNamespace": ns, "targetNamespace": ns, "chart": fields{"kind": "OCIRepository", "spec": source}}
		allowed := change == "private" || change == "public"
		switch change {
		case "private":
		case "public":
			delete(source, "secretRef")
			data["packages.credential"] = ""
			source["ref"] = fields{"digest": ProbeDigest}
		case "url":
			source["url"] = "oci://example.org/team2/http"
		case "path":
			source["url"] = "oci://example.org/team/../http"
		case "sourceRef", "secretRef", "proxySecretRef":
			source[change] = fields{"name": "other"}
		case "ref":
			source["ref"] = fields{"tag": "main"}
		case "credential":
			data["packages.credential"] = ""
		default:
			spec[change] = "other"
		}
		result, _, err := program.Eval(fields{
			"object":    fields{"metadata": fields{"name": "console"}, "spec": spec},
			"variables": fields{"registry": "packages", "source": source},
			"params":    fields{"data": data},
		})
		if err != nil || result.Value() != allowed {
			t.Errorf("%s returned %v, %v", change, result, err)
		}
	}
}

// Both policies see the same operator. Applying the definition policy to
// the platform would reject even a valid digest-only update.
func TestOperatorSourceAdmissionScopes(t *testing.T) {
	type fields = map[string]any
	c := config(t)
	rules := append(definitionResources(c), selfUpdateResources(true)...)
	for _, tc := range []struct {
		operation, namespace, name string
		definition, platform       bool
	}{
		{"UPDATE", coreapi.PlatformNamespace, coreapi.PlatformSource, false, true},
		{"CREATE", coreapi.PlatformNamespace, coreapi.PlatformSource, true, false},
		{"UPDATE", coreapi.PlatformNamespace, "other", true, false},
		{"UPDATE", coreapi.DefaultWorkloads, coreapi.PlatformSource, true, false},
		{"UPDATE", coreapi.DefaultWorkloads, "chomage-def-http", true, false},
		{"CREATE", coreapi.DefaultWorkloads, "chomage-def-http", true, false},
	} {
		request := fields{"operation": tc.operation, "namespace": tc.namespace, "name": tc.name,
			"userInfo": fields{"username": "system:serviceaccount:" + coreapi.OperatorNamespace + ":" + Operator}}
		seen := 0
		for _, o := range rules {
			if o.Kind != "ValidatingAdmissionPolicy" || (o.Metadata.Name != DefinitionSourcePolicy && o.Metadata.Name != SelfUpdate) {
				continue
			}
			seen++
			spec := o.Fields["spec"].(fields)
			resource := spec["matchConstraints"].(fields)["resourceRules"].([]fields)[0]
			match := slices.Contains(resource["operations"].([]string), tc.operation)
			if names, ok := resource["resourceNames"].([]string); ok {
				match = match && slices.Contains(names, tc.name)
			}
			for _, condition := range spec["matchConditions"].([]fields) {
				result, _, err := admissionProgram(t, condition["expression"].(string)).Eval(fields{"request": request})
				if err != nil {
					t.Fatal(err)
				}
				match = match && result.Value() == true
			}
			want := tc.definition
			if o.Metadata.Name == SelfUpdate {
				want = tc.platform
			}
			if match != want {
				t.Errorf("%s matched %+v: %v", o.Metadata.Name, tc, match)
			}
		}
		if seen != 2 {
			t.Fatal("missing admission policy")
		}
	}
}
