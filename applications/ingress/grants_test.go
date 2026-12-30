package main

import (
	"errors"
	"fmt"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kt "k8s.io/client-go/testing"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

func TestSharedGrantObservation(t *testing.T) {
	ctx, c := t.Context(), client()
	r := &reconciler{client: c}
	api := c.Resource(grants).Namespace("shared")
	grant := &u.Unstructured{Object: object{"apiVersion": group + "/v1", "kind": "ReferenceGrant",
		"metadata": object{"namespace": "shared", "name": "allow"},
		"spec": object{
			"from": []any{object{"group": group, "kind": "HTTPRoute", "namespace": "apps"}},
			"to":   []any{object{"group": "", "kind": "Service"}},
		}}}
	_, err := api.Create(ctx, grant, meta.CreateOptions{})
	check(t, err)
	reads := 0
	c.PrependReactor("list", "referencegrants", func(kt.Action) (bool, runtime.Object, error) {
		reads++
		if reads == 1 {
			return true, nil, apierrors.NewServiceUnavailable("grant lookup failed")
		}
		return false, nil, nil
	})
	ref := serviceRef{"apps", "shared", "web"}
	failed := r.newPass(ctx)
	if err := failed.authorizeService(ref); !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("expected unavailable grant list, got %v", err)
	}
	if idx := failed.discoverCertificates(&u.UnstructuredList{}); !apierrors.IsServiceUnavailable(idx.err) || reads != 1 {
		t.Fatalf("certificate discovery did not reuse grant error: %v, reads %d", idx.err, reads)
	}

	p := r.newPass(ctx)
	check(t, p.discoverCertificates(&u.UnstructuredList{}).err)
	check(t, api.Delete(ctx, "allow", meta.DeleteOptions{}))
	for i := range 16 {
		check(t, p.authorizeService(serviceRef{"apps", "shared", gw.ObjectName(fmt.Sprintf("api-%d", i))}))
	}
	if err := p.authorizeService(serviceRef{"apps", "other", "web"}); !errors.Is(err, errRefNotPermitted) {
		t.Fatalf("grant crossed namespaces: %v", err)
	}
	if reads != 2 {
		t.Fatalf("expected one read per pass, got %d", reads)
	}
	if err := r.newPass(ctx).authorizeService(ref); !errors.Is(err, errRefNotPermitted) || reads != 3 {
		t.Fatalf("next pass missed revocation: %v, reads %d", err, reads)
	}
}
