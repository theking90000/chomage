package operator_test

import (
	"encoding/json"
	"os/exec"
	"slices"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/constants"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/strategicpatch"

	"github.com/theking90000/chomage/packages/publish"
)

// Exercise Helm's three-way Secret merge against a live object populated
// independently of both rendered revisions.
func TestIdentityUpgrade(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("requires helm")
	}
	render := func(credential string) map[string]*unstructured.Unstructured {
		t.Helper()
		data, err := exec.Command("helm", "template", "example", "../../distribution/chomage-operator/chart", "--namespace", "chomage-system", "--set-string", "image=example.org/images/operator:test,identity.credential="+credential).CombinedOutput()
		if err != nil {
			t.Fatalf("helm template: %s", data)
		}
		var docs publish.Declarations
		if err := docs.Decode(string(data)); err != nil {
			t.Fatal(err)
		}
		out := map[string]*unstructured.Unstructured{}
		for i := range docs {
			key := docs[i].GetKind()
			if docs[i].GetAPIVersion() == "talos.dev/v1alpha1" {
				key = "Talos" + key
			}
			out[key] = &docs[i]
		}
		sa := out["TalosServiceAccount"]
		if sa == nil || sa.GetName() != "example-talos" || sa.GetNamespace() != "chomage-system" || out["ServiceAccount"] == nil {
			t.Fatal("missing operator ServiceAccounts")
		}
		roles, _, _ := unstructured.NestedStringSlice(sa.Object, "spec", "roles")
		if !slices.Equal(roles, []string{"os:admin"}) {
			t.Fatal("unexpected Talos roles")
		}
		var pod core.PodSpec
		spec, _, _ := unstructured.NestedMap(out["Deployment"].Object, "spec", "template", "spec")
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(spec, &pod); err != nil || len(pod.Containers) != 1 {
			t.Fatal("invalid pod spec")
		}
		volumes := pod.Volumes
		mounts := pod.Containers[0].VolumeMounts
		if len(volumes) == 0 || volumes[0].Secret == nil || volumes[0].Secret.SecretName != sa.GetName() ||
			len(mounts) == 0 || mounts[0].Name != volumes[0].Name || !mounts[0].ReadOnly ||
			mounts[0].MountPath != constants.ServiceAccountMountPath || mounts[0].SubPath != "" {
			t.Fatal("expected rotating Talos ServiceAccount mount")
		}
		return out
	}
	plain := render("")
	if plain["Secret"] != nil || plain["Deployment"] == nil || plain["ClusterRoleBinding"] == nil {
		t.Fatal("unexpected baseline chart")
	}
	if volumes, _, _ := unstructured.NestedSlice(plain["Deployment"].Object, "spec", "template", "spec", "volumes"); len(volumes) != 1 {
		t.Fatal("unexpected identity mount")
	}
	secret := func(ref string) []byte {
		objects := render(ref)
		s := objects["Secret"]
		if s == nil || s.GetAnnotations()["credentials.chomage.dev/identity"] != ref || s.Object["data"] != nil {
			t.Fatal("chart must request only the credential reference")
		}
		volumes, _, _ := unstructured.NestedSlice(objects["Deployment"].Object, "spec", "template", "spec", "volumes")
		if len(volumes) != 2 {
			t.Fatal("expected Talos and identity volumes")
		}
		name, _, _ := unstructured.NestedString(volumes[1].(map[string]any), "secret", "secretName")
		if name != s.GetName() {
			t.Fatal("volume does not reference the requested Secret")
		}
		raw, err := json.Marshal(s.Object)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	old, next := secret("first"), secret("second")
	live, err := strategicpatch.StrategicMergePatch(old, []byte(`{"data":{"identity":"a2V5"}}`), core.Secret{})
	if err != nil {
		t.Fatal(err)
	}
	schema, err := strategicpatch.NewPatchMetaFromStruct(core.Secret{})
	if err != nil {
		t.Fatal(err)
	}
	patch, err := strategicpatch.CreateThreeWayMergePatch(old, next, live, schema, true)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := strategicpatch.StrategicMergePatch(live, patch, core.Secret{})
	if err != nil {
		t.Fatal(err)
	}
	var result core.Secret
	if err := json.Unmarshal(updated, &result); err != nil || string(result.Data["identity"]) != "key" || result.Annotations["credentials.chomage.dev/identity"] != "second" {
		t.Fatal("upgrade lost the identity or failed to update its reference")
	}
}
