package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	admission "k8s.io/api/admission/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestPodRouting(t *testing.T) {
	client := fake.NewSimpleDynamicClient(runtime.NewScheme())
	s := store{client}
	ctx := t.Context()
	for name, provisioner := range map[string]string{"fast": driver, "portable": "other.csi"} {
		sc := &object{Object: fields{"apiVersion": "storage.k8s.io/v1", "kind": "StorageClass", "metadata": fields{"name": name}, "provisioner": provisioner}}
		if _, err := client.Resource(classes).Create(ctx, sc, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for name, spec := range map[string]fields{"data": {"storageClassName": "fast"}, "local": {"storageClassName": "portable"}, "bound": {"volumeName": "pv"}, "static": {"storageClassName": ""}} {
		pvc := &object{Object: fields{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": fields{"name": name, "namespace": "app"}, "spec": spec}}
		if _, err := client.Resource(claims).Namespace("app").Create(ctx, pvc, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pv := &object{Object: fields{"apiVersion": "v1", "kind": "PersistentVolume", "metadata": fields{"name": "pv"}, "spec": fields{"csi": fields{"driver": driver}}}}
	if _, err := client.Resource(pvs).Create(ctx, pv, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	claim := func(name string) core.Volume {
		return core.Volume{VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: name}}}
	}
	ephemeral := core.Volume{VolumeSource: core.VolumeSource{Ephemeral: &core.EphemeralVolumeSource{VolumeClaimTemplate: &core.PersistentVolumeClaimTemplate{Spec: core.PersistentVolumeClaimSpec{StorageClassName: new("fast")}}}}}
	for _, tc := range []struct {
		name, scheduler string
		volumes         []core.Volume
		patch, deny     bool
	}{
		{"no claim", "", nil, false, false},
		{"local", "default-scheduler", []core.Volume{claim("local")}, false, false},
		{"static", "", []core.Volume{claim("static")}, false, false},
		{"portable", "", []core.Volume{claim("data")}, true, false},
		{"mixed", "default-scheduler", []core.Volume{claim("local"), claim("data")}, true, false},
		{"custom", "other", []core.Volume{claim("data")}, false, false},
		{"already routed", "portable", []core.Volume{claim("data")}, false, false},
		{"bound", "", []core.Volume{claim("bound")}, true, false},
		{"ephemeral", "", []core.Volume{ephemeral}, true, false},
		{"missing", "", []core.Volume{claim("missing")}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(core.Pod{Spec: core.PodSpec{SchedulerName: tc.scheduler, Volumes: tc.volumes}})
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(admission.AdmissionReview{Request: &admission.AdmissionRequest{UID: "uid", Namespace: "app", Operation: admission.Create, Resource: meta.GroupVersionResource{Version: "v1", Resource: "pods"}, Object: runtime.RawExtension{Raw: raw}}})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			s.route(w, httptest.NewRequest("POST", "/route", bytes.NewReader(body)))
			var review admission.AdmissionReview
			if err := json.Unmarshal(w.Body.Bytes(), &review); err != nil {
				t.Fatal(err)
			}
			r := review.Response
			if r == nil || r.UID != "uid" || r.Allowed == tc.deny || (len(r.Patch) > 0) != tc.patch {
				t.Fatal(w.Body.String())
			}
			if tc.patch && (r.PatchType == nil || *r.PatchType != admission.PatchTypeJSONPatch || string(r.Patch) != `[{"op":"add","path":"/spec/schedulerName","value":"portable"}]`) {
				t.Fatal(string(r.Patch))
			}
		})
	}
}
