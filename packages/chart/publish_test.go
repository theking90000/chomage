package chart

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/publish"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/runner"
)

type round func(context.Context) (base.Result, error)

func (f round) Reconcile(ctx context.Context) (base.Result, error) { return f(ctx) }

func TestBootstrapAndHandoff(t *testing.T) {
	// The ephemeral source must never supply a UID or status for the cluster.
	var intent publish.Declarations
	if err := intent.Decode(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: "oci://example.org/charts"}
---
apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: demo, uid: local}
spec:
  chart: demo
  version: "1.0.0"
  repositoryRef: {name: official}
  values: {nested: {flags: [true, false]}}
status: {ready: true}
`); err != nil {
		t.Fatal(err)
	}
	local := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{packages: "PackageList", repositories: "RepositoryList"}, &intent[0], &intent[1])
	var host server.Reconciler
	defer host.Destroy()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var config []byte
	ctx = server.WithChild(ctx, round(func(ctx context.Context) (base.Result, error) {
		api, err := resources.ClientFromContext(ctx)
		if err != nil {
			return base.Result{}, err
		}
		config, err = resources.KubeconfigFromContext(ctx)
		if err != nil {
			return base.Result{}, err
		}
		return publishTo(ctx, local, api)
	}))
	if r, err := runner.RunUntilSettled(ctx, &host, 100*time.Millisecond); err != nil || r.State != base.Converged {
		t.Fatalf("publish: %+v %v", r, err)
	}
	target := resources.WithKubeconfig(ctx, config)
	if r, err := runner.Run(target, Resources()); err != nil || r.State != base.Converged {
		t.Fatalf("handoff: %+v %v", r, err)
	}
	api, err := resources.ClientFromContext(target)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := api.Resource(packages).Get(ctx, "demo", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if obj.GetUID() == "" || obj.GetUID() == "local" || obj.Object["status"] != nil {
		t.Fatal("copied local metadata or status")
	}
}
