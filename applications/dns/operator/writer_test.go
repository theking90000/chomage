package operator

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/evidence"
)

func fixtureWriter(id string, z api.DNSZone, profile evidence.Zone, now time.Time) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": writerGVR.GroupVersion().String(), "kind": "RestrictedWorkload", "spec": writerSpec(id, z),
		"status": map[string]any{"observedGeneration": int64(2), "sourceReady": true, "binding": map[string]any{
			"keyUID": "credential", "keyRevision": "v1", "key": z.Spec.Key, "provider": profile.Provider, "accountID": profile.AccountID,
			"zoneID": profile.ZoneID, "domain": profile.Domain, "installationID": id, "approved": true, "validUntil": now.Add(time.Minute).Format(time.RFC3339Nano),
		}},
	}}
	obj.SetNamespace(api.Namespace)
	obj.SetName(writerName(z))
	obj.SetUID(types.UID("writer-" + string(z.UID)))
	obj.SetResourceVersion("5")
	obj.SetGeneration(2)
	want, _, err := resolveWriter(obj, id, z, now)
	if err != nil {
		panic(err)
	}
	obj.Object["spec"] = want
	return obj
}

func TestWriterScope(t *testing.T) {
	id := "e6d51aa7-9c2e-4441-8c43-495a53ce720b"
	now := time.Now()
	profile := evidence.Zone{InstallationID: id, Provider: "test-provider", AccountID: "tenant", ZoneID: "zone", Domain: "example.org"}
	z := api.DNSZone{ObjectMeta: metav1.ObjectMeta{Name: "example", UID: "zone-uid", Generation: 1}, Spec: api.ZoneSpec{Provider: profile.Provider, Domain: profile.Domain, Key: "opaque-example"}}
	obj := fixtureWriter(id, z, profile, now)
	b, err := writerBinding(obj, id, z, now)
	if err != nil || b.Zone != profile {
		t.Fatal("missing approved binding")
	}
	args, _, _ := unstructured.NestedSlice(obj.Object, "spec", "workload", "args")
	for _, flag := range []string{"--source=crd", "--namespace=" + profile.Namespace(), "--provider=" + profile.Provider, "--zone-id-filter=zone", "--domain-filter=example.org", "--txt-owner-id=" + profile.OwnerID(), "--policy=sync"} {
		if !slices.Contains(args, any(flag)) {
			t.Fatal("missing writer filter", flag)
		}
	}
	if _, err := writerBinding(obj, id, z, b.ValidUntil); err == nil {
		t.Fatal("accepted expired binding")
	}
	for field, value := range map[string]any{"accountID": "other", "zoneID": "other", "keyUID": "replacement", "keyRevision": "v2", "approved": false} {
		changed := obj.DeepCopy()
		if err := unstructured.SetNestedField(changed.Object, value, "status", "binding", field); err != nil {
			t.Fatal(err)
		}
		if _, err := writerBinding(changed, id, z, now); err == nil {
			t.Fatal("accepted conflicting binding", field)
		}
	}
}

func TestWriterLifecycle(t *testing.T) {
	t.Setenv("EXTERNAL_DNS_IMAGE", writerImage)
	profile := sourceZone()
	id := profile.InstallationID
	z := api.DNSZone{ObjectMeta: metav1.ObjectMeta{Name: "example", UID: "zone-uid", Generation: 1}, Spec: api.ZoneSpec{Provider: profile.Provider, Domain: profile.Domain, Key: "opaque-example"}}
	path := "/apis/workloads.chomage.dev/v1/namespaces/chomage-apps/restrictedworkloads"
	name := writerName(z)
	now := time.Now()
	var live *unstructured.Unstructured
	writes := 0
	stub := roundTrip(func(req *http.Request) (*http.Response, error) {
		code := 200
		switch req.Method + " " + req.URL.Path {
		case "GET " + path + "/" + name:
		case "POST " + path:
			if live != nil || json.NewDecoder(req.Body).Decode(&live) != nil || live.Object["spec"].(map[string]any)["workload"] != nil {
				t.Fatal("writer started before binding")
			}
			live.SetUID("writer")
			live.SetResourceVersion("4")
			live.SetGeneration(2)
			live.Object["status"] = fixtureWriter(id, z, profile, now).Object["status"]
			writes++
		case "PUT " + path + "/" + name:
			var next unstructured.Unstructured
			if json.NewDecoder(req.Body).Decode(&next) != nil || next.GetUID() != live.GetUID() || next.GetResourceVersion() != live.GetResourceVersion() {
				t.Fatal("unsafe writer replacement")
			}
			live = &next
			live.SetGeneration(3)
			live.SetResourceVersion("5")
			live.Object["status"].(map[string]any)["observedGeneration"] = int64(3)
			writes++
		case "DELETE " + path + "/" + name:
			var opts metav1.DeleteOptions
			if json.NewDecoder(req.Body).Decode(&opts) != nil || opts.Preconditions == nil || opts.Preconditions.UID == nil || *opts.Preconditions.UID != "writer" || opts.Preconditions.ResourceVersion == nil || *opts.Preconditions.ResourceVersion != "5" {
				t.Fatal("unsafe delete")
			}
			live = nil
			writes++
		default:
			t.Fatal("unexpected operation", req.Method, req.URL.Path)
		}
		var body any = live
		if live == nil {
			status := metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: "Success"}
			if req.Method == "GET" {
				code = 404
				status.Status = "Failure"
				status.Code = 404
				status.Reason = metav1.StatusReasonNotFound
				status.Details = &metav1.StatusDetails{Name: name}
			}
			body = status
		}
		out, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(out))}, nil
	})
	c, err := dynamic.NewForConfig(&rest.Config{Host: "https://kubernetes.invalid", Transport: stub, QPS: -1})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if obj, err := writer(t.Context(), c, id, z, false); obj != nil || err != nil {
			t.Fatal("premature readiness", err)
		}
	}
	obj, err := writer(t.Context(), c, id, z, false)
	if err != nil || writes != 2 {
		t.Fatal("not converged", err)
	}
	if _, err := writerBinding(obj, id, z, now); err != nil {
		t.Fatal(err)
	}
	stale := obj.DeepCopy()
	stale.SetResourceVersion("4")
	if _, err := writer(t.Context(), c, id, z, true, stale); err == nil || writes != 2 {
		t.Fatal("stale proof authorized deletion")
	}
	if got, err := writer(t.Context(), c, id, z, true, obj); err != nil || got == nil || writes != 3 {
		t.Fatal("deletion must await confirmation", err)
	}
	if got, err := writer(t.Context(), c, id, z, true, obj); err != nil || got != nil || writes != 3 {
		t.Fatal("retirement did not converge", err)
	}
}
