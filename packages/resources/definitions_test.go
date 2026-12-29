package resources_test

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

const crd = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: httpmessages.http.example.org
spec:
  group: http.example.org
  names: {kind: HTTPMessage, plural: httpmessages}
  scope: Cluster
  versions:
  - name: v1alpha1
    served: true
    deprecated: false
    storage: true
    schema:
      openAPIV3Schema:
        type: object
`

type consumer struct{ calls int }

func (c *consumer) Reconcile(ctx context.Context) (base.Result, error) {
	c.calls++
	return base.Result{State: base.Converged}, nil
}

func TestDefinitions(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	var host server.Reconciler
	defer host.Destroy()
	files := fstest.MapFS{"crds/http.yaml": {Data: []byte(crd)}}
	child := &consumer{}
	ctx := server.WithChild(t.Context(), compose.Sequential{resources.Definitions(files), child})
	check := func(state base.State, calls int) {
		t.Helper()
		got, err := host.Reconcile(ctx)
		if err != nil || got.State != state || child.calls != calls {
			t.Fatalf("want state %v and %d calls, got %+v and %d calls: %v", state, calls, got, child.calls, err)
		}
	}
	check(base.Pending, 0)
	check(base.Converged, 1)
	files["crds/http.yaml"].Data = []byte(crd + "        description: An HTTP message\n")
	check(base.Pending, 1)
	check(base.Converged, 2)

	// The same reconciler must switch clients when the host replaces its API.
	host.Destroy()
	check(base.Pending, 2)
	check(base.Converged, 3)
}
