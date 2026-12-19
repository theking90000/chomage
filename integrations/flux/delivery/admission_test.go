package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const policyID = "ValidatingAdmissionPolicy//" + flux.CRDInstaller

// Construct the live exception independently from the renderer.
func handoffPolicy(t *testing.T, o kubernetes.Object) obj {
	t.Helper()
	raw, err := declared(o)
	must(t, err)
	rule := child(raw, "spec")["validations"].([]any)[0].(obj)
	const start = "(oldObject == null ||"
	rule["expression"] = strings.Replace(field(rule, "expression"), start, start+`
  (oldObject.metadata.labels[?'chomage.dev/owner'].orValue('') == 'bootstrap' &&
   oldObject.metadata.labels[?'chomage.dev/instance'].orValue('') == '`+o.Metadata.Labels[flux.InstanceLabel]+`') ||`, 1)
	return raw
}

func handoff(t *testing.T) (*client, *fakeAPI) {
	t.Helper()
	k, f := fixture(t, "empty", oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: intent.DefaultPlatform()}
	must(t, k.bindScope())
	for _, o := range k.desired() {
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
	}
	f.live[policyID]["spec"] = handoffPolicy(t, f.expected[policyID])["spec"]
	for _, name := range flux.CRDNames() {
		o := kubernetes.Resource("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", name, nil)
		o.Metadata.Labels = map[string]string{"helm.toolkit.fluxcd.io/name": flux.CRDs, "helm.toolkit.fluxcd.io/namespace": flux.CRDs}
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
	}
	return k, f
}

func TestInstallerHandoff(t *testing.T) {
	const definition = "CustomResourceDefinition//machines.chomage.dev"
	for _, problem := range []string{"", "absent", "other instance", "weaker enforcement", "unmanaged", "unreadable", "binding changed", "owner changed", "stale policy", "lost reply"} {
		t.Run(problem, func(t *testing.T) {
			ctx := t.Context()
			k, f := handoff(t)
			policy := f.live[policyID]
			spec := child(policy, "spec")
			labels := child(child(f.live[definition], "metadata"), "labels")
			preflight := false
			switch problem {
			case "absent":
				delete(f.live, definition)
			case "other instance":
				preflight = true
				spec["validations"].([]any)[0].(obj)["expression"] = flux.CRDValidation("00000000-0000-4000-8000-000000000001")
			case "weaker enforcement":
				preflight = true
				spec["failurePolicy"] = "Ignore"
			case "unmanaged":
				preflight = true
				delete(labels, "helm.toolkit.fluxcd.io/namespace")
			case "unreadable":
				preflight = true
				k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
					if strings.HasSuffix(path, "/machines.chomage.dev") {
						return nil, errors.New("unavailable")
					}
					return f.run(ctx, method, path, body)
				}
			}
			changes, err := k.inspectAll(ctx, k.desired())
			if len(f.writes) != 0 {
				t.Fatal("plan wrote to the API")
			}
			if preflight {
				if err == nil || len(changes) != 0 {
					t.Fatal("unverified handoff")
				}
				return
			}
			must(t, err)
			if len(changes) != 1 || !changes[0].restrictsCRDs() || len(changes[0].patch) != 4 {
				t.Fatal("expected a conditional tightening", len(changes))
			}
			switch problem {
			case "binding changed":
				child(f.live["ValidatingAdmissionPolicyBinding//"+flux.CRDInstaller], "spec")["validationActions"] = []any{"Warn"}
			case "owner changed":
				labels["helm.toolkit.fluxcd.io/name"] = "foreign"
			case "stale policy":
				child(policy, "metadata")["resourceVersion"] = "101"
			case "lost reply":
				k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
					b, err := f.run(ctx, method, path, body)
					if method == "PATCH" {
						return nil, errRequest
					}
					return b, err
				}
			}
			err = k.applyChanges(ctx, changes, nil, &Result{})
			if problem != "" && problem != "absent" && problem != "lost reply" {
				if err == nil || len(f.writes) != 0 {
					t.Fatal("wrote after a concurrent change")
				}
				return
			}
			if (err != nil) != (problem == "lost reply") || len(f.writes) != 1 || f.writes[0] != "patch "+policyID {
				t.Fatal("expected one patch", f.writes, err)
			}
			again, err := k.inspectAll(ctx, k.desired())
			must(t, err)
			if len(again) != 0 {
				t.Fatal("repeated handoff")
			}
		})
	}
}
