package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/applications/dns/operator/evidence"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

func sourceZone() evidence.Zone {
	return evidence.Zone{Provider: "example", InstallationID: "e6d51aa7-9c2e-4441-8c43-495a53ce720b", AccountID: "account", ZoneID: "id", Domain: "example.org"}
}

func TestSourceUnion(t *testing.T) {
	z := sourceZone()
	for kind, value := range map[string]string{"TXT": `"first" "second"`, "CNAME": "alias.example.org.", "AAAA": "2001:db8::1", "A": "192.0.2.1", "SRV": "10 20 443 host.example.org."} {
		domain := "www.example.org"
		if kind == "SRV" {
			domain = "_https._tcp.example.org"
		}
		key := plan.Key{ZoneUID: "zone", Domain: domain, Type: kind}
		members := []plan.Member{{Name: "one", UID: "1", Generation: 1, Value: value}, {Name: "two", UID: "2", Generation: 2, Value: value}}
		obj, err := (membership{Zone: z, Key: key, Active: members}).endpoint()
		if err != nil {
			t.Fatal(kind, err)
		}
		obj.SetUID("child")
		obj.SetResourceVersion("42")
		k, s, err := decodeSource(obj, z, key.ZoneUID)
		if err != nil || k != key || !slices.Equal(s.Active, members) {
			t.Fatal(kind, "lost ownership", err)
		}
		if _, _, err := decodeSource(obj, z, "replacement"); err == nil {
			t.Fatal("adopted stale zone")
		}
		endpoints, _, _ := unstructured.NestedSlice(obj.Object, "spec", "endpoints")
		targets, _, _ := unstructured.NestedStringSlice(endpoints[0].(map[string]any), "targets")
		if len(endpoints) != 1 || !slices.Equal(targets, []string{value}) {
			t.Fatal(kind, "wrong union", targets)
		}
		obj.Object["spec"] = map[string]any{"endpoints": []any{}}
		if _, _, err := decodeSource(obj, z, key.ZoneUID); err == nil {
			t.Fatal("accepted inconsistent membership")
		}
	}
}

func TestConditionalSourceWithdrawal(t *testing.T) {
	z := sourceZone()
	key := plan.Key{ZoneUID: "zone", Domain: "www.example.org", Type: "A"}
	members := []plan.Member{{Name: "one", UID: "1", Generation: 1, Value: "192.0.2.1"}}
	path := "/apis/externaldns.k8s.io/v1alpha1/namespaces/" + z.Namespace() + "/dnsendpoints"
	child := path + "/" + z.ChildName(key.Domain, key.Type)
	var live unstructured.Unstructured
	var deleted, partial bool
	stub := roundTrip(func(req *http.Request) (*http.Response, error) {
		var body any = &live
		switch req.Method + " " + req.URL.Path {
		case "POST " + path:
			if json.NewDecoder(req.Body).Decode(&live) != nil {
				t.Fatal("invalid source")
			}
			live.SetUID("child")
			live.SetResourceVersion("42")
		case "GET " + child:
		case "GET " + path:
			list := &unstructured.UnstructuredList{Items: []unstructured.Unstructured{live}}
			list.SetResourceVersion("45")
			list.SetAPIVersion(live.GetAPIVersion())
			list.SetKind("DNSEndpointList")
			if partial {
				list.SetContinue("more")
			}
			body = list
		case "PATCH " + child:
			var p []struct {
				Op, Path string
				Value    any
			}
			if json.NewDecoder(req.Body).Decode(&p) != nil || len(p) != 4 ||
				p[0].Op != "test" || p[0].Path != "/metadata/uid" || p[0].Value != "child" ||
				p[1].Op != "test" || p[1].Path != "/metadata/resourceVersion" || p[1].Value != "42" ||
				p[2].Path != "/metadata/annotations/dns.chomage.dev~1source" || p[3].Path != "/spec" {
				t.Fatal("unsafe source patch")
			}
			live.SetAnnotations(map[string]string{sourceAnnotation: p[2].Value.(string)})
			live.Object["spec"] = p[3].Value
			live.SetResourceVersion("43")
		case "DELETE " + child:
			var opts metav1.DeleteOptions
			if json.NewDecoder(req.Body).Decode(&opts) != nil || opts.Preconditions == nil || opts.Preconditions.UID == nil || *opts.Preconditions.UID != "child" || opts.Preconditions.ResourceVersion == nil || *opts.Preconditions.ResourceVersion != "43" {
				t.Fatal("unsafe deletion")
			}
			deleted = true
		default:
			t.Fatal("unexpected operation", req.Method, req.URL.Path)
		}
		out, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(out))}, nil
	})
	c, err := dynamic.NewForConfig(&rest.Config{Host: "https://kubernetes.invalid", Transport: stub, QPS: -1})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := applySource(ctx, c, z, plan.Difference{Action: "Create", Key: key, Active: members}); err != nil {
		t.Fatal(err)
	}
	partial = true
	if _, err := listSources(ctx, c, z, key.ZoneUID); err == nil {
		t.Fatal("accepted partial inventory")
	}
	partial = false
	d := plan.Difference{Action: "Delete", Key: key, UID: "child", Version: "42"}
	if applySource(ctx, c, z, d) == nil || deleted {
		t.Fatal("deleted live set")
	}
	if err := applySource(ctx, c, z, plan.Difference{Action: "Replace", Key: key, UID: d.UID, Version: d.Version, Retiring: members}); err != nil {
		t.Fatal(err)
	}
	got, err := listSources(ctx, c, z, key.ZoneUID)
	if err != nil || len(got[key].Active) != 0 || !slices.Equal(got[key].Retiring, members) {
		t.Fatal("lost retiring contributor", err)
	}
	if applySource(ctx, c, z, d) == nil || deleted {
		t.Fatal("accepted obsolete revision")
	}
	d.Version = got[key].Version
	if err := applySource(ctx, c, z, d); err != nil || !deleted {
		t.Fatal("withdrawal failed", err)
	}
}
