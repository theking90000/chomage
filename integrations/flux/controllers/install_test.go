package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func synthetic() instance.Config {
	return instance.Config{Cluster: instance.Cluster{
		Name: "synthetic", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: Version,
		Trust: instance.Trust{TalosCA: "sha256:" + strings.Repeat("a", 64), KubernetesCA: "sha256:" + strings.Repeat("b", 64), SystemUID: systemUID},
	}, Machines: map[string]coreapi.Machine{"hub": {
		Role: "controlplane", Address: "192.0.2.10", Arch: "amd64", Firmware: "uefi",
		Identity: coreapi.Identity{UUID: "11111111-2222-4333-8444-555555555555", MAC: "02:00:00:00:00:11", Disk: "/dev/vda", Bytes: 16 << 30},
	}}}
}

func withApplication(t *testing.T, c instance.Config) instance.Config {
	t.Helper()
	c.GitOps = &coreapi.GitOps{
		Repository: "ssh://git@example.org/owner/instance.git", Branch: "main",
	}
	c.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/charts"}}
	c.Applications = map[string]coreapi.Application{"example": {Package: coreapi.Package{Registry: "packages", Name: "example"}, Version: "1.0.0"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c
}

type fake struct {
	mu               sync.Mutex
	uid              string
	evidence         reconcile.State
	live             map[string]object
	preview, created []string
	intercept        func(object, bool) error
	foreign, partial string
	helmReads        int
	helmReply        func(object) (object, error)
}

func fresh() *fake {
	c := synthetic()
	m := c.Machines["hub"]
	return &fake{uid: systemUID, live: map[string]object{}, evidence: reconcile.State{
		SystemUID: systemUID, Kubernetes: c.Cluster.Kubernetes, Voters: 1, HealthyVoters: 1,
		Machines: map[string]reconcile.Machine{"hub": {
			Phase: reconcile.Installed, Identity: m.Identity, Arch: m.Arch, Firmware: m.Firmware, Role: m.Role,
			Talos: c.Cluster.Talos, Ready: new(true), Healthy: new(true), Memory: &reconcile.Capacity{AllocatableMiB: 1290, RequestedMiB: 1100},
		}},
	}}
}

func (k *fake) state(context.Context) (reconcile.State, error) { return k.evidence, nil }

const helmPath = "/apis/helm.toolkit.fluxcd.io/v2/helmreleases"

func (k *fake) get(_ context.Context, path string) (object, error) {
	if path == "/api/v1/namespaces/kube-system" {
		return object{"kind": "Namespace", "apiVersion": "v1", "metadata": object{"name": "kube-system", "uid": k.uid}}, nil
	}
	if path == "/api/v1/namespaces/flux-system" {
		return k.live["Namespace/flux-system"], nil
	}
	kind := ""
	for name, route := range collections {
		if route == path {
			kind = name
		}
	}
	switch path {
	case "/apis/apps/v1/deployments":
		kind = "Deployment"
	case "/api/v1/namespaces/flux-system/pods":
		kind = "Pod"
	}
	api := "v1"
	if kind != "" && strings.HasPrefix(path, "/apis/") {
		api = strings.Join(strings.Split(path, "/")[2:4], "/")
	}
	// The API serves only versions the installed CRD explicitly advertises.
	// In particular, HelmRelease has no v1 endpoint in this release.
	for _, o := range k.live {
		if o["kind"] == "CustomResourceDefinition" {
			spec := child(o, "spec")
			for _, entry := range array(spec, "versions") {
				v := entry.(object)
				served := field(spec, "group") + "/" + field(v, "name")
				if v["served"] == true && path == "/apis/"+served+"/"+field(child(spec, "names"), "plural") {
					kind, api = field(child(spec, "names"), "kind"), served
				}
			}
		}
	}
	if kind == "" {
		return nil, errAPI
	}
	items := []any{}
	for _, o := range k.live {
		if o["kind"] == kind {
			items = append(items, o)
		}
	}
	if kind == k.foreign {
		items = append(items, object{"metadata": object{"name": "unexpected"}})
	}
	meta := object{}
	if kind == k.partial {
		meta["continue"] = "more"
	}
	reply := object{"apiVersion": api, "kind": kind + "List", "metadata": meta, "items": items}
	if path == helmPath {
		k.helmReads++
		if k.helmReply != nil {
			return k.helmReply(reply)
		}
	}
	return reply, nil
}

func (k *fake) create(_ context.Context, want object, preview bool) (object, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.live[id(want)] != nil {
		return nil, errChanged
	}
	b, _ := json.Marshal(want)
	var got object
	if json.Unmarshal(b, &got) != nil {
		return nil, errAPI
	}
	m := child(got, "metadata")
	m["uid"] = fmt.Sprintf("00000000-1111-4222-8333-%012d", len(k.live)+1)
	m["resourceVersion"] = "1"
	m["managedFields"] = []any{object{
		"manager": manager, "operation": "Update", "apiVersion": got["apiVersion"], "fieldsType": "FieldsV1",
		"fieldsV1": object{"f:metadata": object{
			"f:labels":      object{"f:" + flux.OwnerLabel: object{}, "f:" + flux.InstanceLabel: object{}},
			"f:annotations": object{"f:" + exportAnnotation: object{}, "f:" + namespaceAnnotation: object{}},
		}},
	}}
	switch got["kind"] {
	case "ClusterRoleBinding":
		child(array(m, "managedFields")[0].(object), "fieldsV1")["f:subjects"] = object{}
	case "Namespace":
		child(m, "labels")["kubernetes.io/metadata.name"] = namespace
		got["spec"] = object{"finalizers": []any{"kubernetes"}}
	case "CustomResourceDefinition":
		child(got, "spec")["conversion"] = object{"strategy": "None"}
		got["status"] = object{"conditions": []any{object{"type": "Established", "status": "True"}}}
	case "Service":
		spec := child(got, "spec")
		spec["clusterIP"] = "10.96.0.10"
		spec["clusterIPs"] = []any{"10.96.0.10"}
		spec["ipFamilies"] = []any{"IPv4"}
		spec["sessionAffinity"] = "None"
		spec["internalTrafficPolicy"] = "Cluster"
		spec["ipFamilyPolicy"] = "SingleStack"
	case "Deployment":
		m["generation"] = float64(1)
		child(m, "annotations")["deployment.kubernetes.io/revision"] = "1"
		got["status"] = object{"observedGeneration": float64(1), "replicas": float64(1), "readyReplicas": float64(1), "updatedReplicas": float64(1), "availableReplicas": float64(1)}
		spec := child(got, "spec")
		spec["revisionHistoryLimit"] = float64(10)
		spec["progressDeadlineSeconds"] = float64(600)
		if spec["strategy"] == nil {
			spec["strategy"] = object{"type": "RollingUpdate", "rollingUpdate": object{"maxUnavailable": "25%", "maxSurge": "25%"}}
		}
		pod := child(spec, "template", "spec")
		pod["serviceAccount"] = pod["serviceAccountName"]
		pod["restartPolicy"] = "Always"
		pod["schedulerName"] = "default-scheduler"
		pod["dnsPolicy"] = "ClusterFirst"
		container := array(pod, "containers")[0].(object)
		for _, env := range array(container, "env") {
			if ref := child(env.(object), "valueFrom", "resourceFieldRef"); ref != nil && ref["divisor"] == nil {
				ref["divisor"] = "0"
			}
		}
		child(container, "resources", "limits")["cpu"] = "1"
		container["terminationMessagePath"] = "/dev/termination-log"
		container["terminationMessagePolicy"] = "File"
	}
	if k.intercept != nil {
		if err := k.intercept(got, preview); err != nil {
			return nil, err
		}
	}
	if preview {
		k.preview = append(k.preview, id(got))
	} else {
		k.created = append(k.created, id(got))
		k.live[id(got)] = got
		if id(got) == helmDeployment {
			k.evidence.Flux.HelmReady = true
		}
	}
	return got, nil
}

func approve(instance.Config, []string) bool { return true }

func TestResumeAfterRejectedDeploymentPreview(t *testing.T) {
	docs := resources(t, false)
	c, k := synthetic(), fresh()
	k.intercept = func(o object, dry bool) error {
		if dry && id(o) == "Deployment/source-controller" {
			container := array(child(o, "spec", "template", "spec"), "containers")[0].(object)
			for _, env := range array(container, "env") {
				if ref := child(env.(object), "valueFrom", "resourceFieldRef"); ref != nil {
					ref["divisor"] = "2"
				}
			}
		}
		return nil
	}
	opts := Options{Authorize: approve}
	_, err := install(t.Context(), k, c, opts, docs)
	if !errors.Is(err, errForeign) || !strings.Contains(err.Error(), "resourceFieldRef/divisor") || len(k.created) != len(docs)-2 {
		t.Fatal("unexpected divisor must block the dry run before either deployment", err)
	}
	k.intercept = nil
	result, err := install(t.Context(), k, c, opts, docs)
	if err != nil || !result.Verified || !slices.Equal(result.Applied, []string{"create Deployment/source-controller", "create Deployment/kustomize-controller"}) {
		t.Fatal("expected only the two missing controllers", err, result)
	}
}

func TestOfflineCreateResumeAndNoop(t *testing.T) {
	docs := resources(t, false)
	c, k := synthetic(), fresh()
	plan, err := install(t.Context(), k, c, Options{PlanOnly: true, Authorize: approve}, docs)
	if err != nil || plan.Verified || len(plan.Proposed) != 22 || len(k.created)+len(k.preview) != 0 {
		t.Fatal("expected read-only plan", err)
	}
	for _, opt := range []Options{{}, {Authorize: func(instance.Config, []string) bool { return false }}} {
		if _, err = install(t.Context(), k, c, opt, docs); err == nil || len(k.created)+len(k.preview) != 0 {
			t.Fatal("unapproved create")
		}
	}
	k.intercept = func(o object, dry bool) error {
		if !dry && id(o) == "Deployment/kustomize-controller" {
			return errAPI
		}
		return nil
	}
	first, err := install(t.Context(), k, c, Options{Authorize: approve}, docs)
	if !errors.Is(err, errAPI) || len(first.Applied) < 20 || len(first.Applied) > 21 || first.Verified {
		t.Fatal("expected late interruption", err, len(first.Applied))
	}
	k.intercept = nil
	resumed, err := install(t.Context(), k, c, Options{Authorize: approve}, docs)
	if err != nil || !resumed.Verified || !slices.Contains(resumed.Applied, "create Deployment/kustomize-controller") || len(first.Applied)+len(resumed.Applied) != 22 || len(k.created) != 22 {
		t.Fatal("cannot resume exact prefix", err, resumed)
	}
	second, err := install(t.Context(), k, c, Options{}, docs)
	if err != nil || !second.Verified || len(second.Proposed)+len(second.Applied) != 0 || len(k.created) != 22 {
		t.Fatal("not idempotent", err)
	}
	// A mismatched export without an Application cannot
	// request a privilege change, even with sufficient spare capacity.
	k.evidence.Machines["hub"].Memory.RequestedMiB = 900
	k.evidence.Flux = reconcile.Flux{Observed: true, SourceReady: true, KustomizeReady: true, Version: Version}
	preview := len(k.preview)
	unexpected := func(instance.Config, []string) bool {
		t.Fatal("requested authority to upgrade an existing installation")
		return false
	}
	if _, err = install(t.Context(), k, c, Options{Helm: true, Authorize: unexpected}, resources(t, true)); !errors.Is(err, errForeign) ||
		len(k.created) != 22 || len(k.preview) != preview {
		t.Fatal("failed to block an existing installation upgrade", err)
	}
}

func TestRepairMissingResourcesWithActiveBinding(t *testing.T) {
	c := withApplication(t, synthetic())
	docs := resources(t, false)
	k := ownedBase(t, c, docs, true)
	delete(k.live, "Service/source-controller")
	delete(k.live, "Deployment/source-controller")
	want := []string{"create Service/source-controller", "create Deployment/source-controller"}
	plan, err := install(t.Context(), k, c, Options{PlanOnly: true}, docs)
	if err != nil || !slices.Equal(plan.Proposed, want) || len(k.created) != 0 {
		t.Fatal("repair plan", plan, err)
	}
	result, err := install(t.Context(), k, c, Options{Authorize: approve}, docs)
	if err != nil || !result.Verified || !slices.Equal(result.Applied, want) {
		t.Fatal("repair", result, err)
	}
	again, err := install(t.Context(), k, c, Options{}, docs)
	if err != nil || !again.Verified || len(again.Proposed) != 0 || len(k.created) != 2 {
		t.Fatal("expected a no-op after repair", again, err)
	}
}

func TestHelmRequiresAnAdditionalSlot(t *testing.T) {
	c, k := withApplication(t, synthetic()), fresh()
	docs := resources(t, true)
	opts := Options{Helm: true, Authorize: approve}
	if _, err := install(t.Context(), k, c, opts, docs); !errors.Is(err, errCapacity) || len(k.created) != 0 {
		t.Fatal("insufficient memory was ignored", err)
	}
	k.evidence.Machines["hub"].Memory.RequestedMiB = 1098
	r, err := install(t.Context(), k, c, opts, docs)
	if err != nil || !r.Verified || len(k.created) != 25 || k.live["Deployment/helm-controller"] == nil || k.helmReads == 0 {
		t.Fatal("Helm installation failed", err)
	}
	if _, err := k.get(t.Context(), "/apis/helm.toolkit.fluxcd.io/v1/helmreleases"); !errors.Is(err, errAPI) {
		t.Fatal("fake API unexpectedly serves HelmRelease v1")
	}
	k.foreign = "HelmRelease"
	k.evidence.Flux = reconcile.Flux{Observed: true, SourceReady: true, KustomizeReady: true, HelmReady: true, Version: Version}
	noop, err := install(t.Context(), k, c, Options{Helm: true}, docs)
	if err != nil || !noop.Verified || len(noop.Proposed)+len(noop.Applied) != 0 || len(k.created) != 25 || len(k.preview) != 25 {
		t.Fatal("verified Helm installation with existing reconciliations was not a no-op", err)
	}
}

func TestRolloutWithOldReplica(t *testing.T) {
	c, docs := synthetic(), resources(t, false)
	k := ownedBase(t, c, docs, false)
	status := child(k.live["Deployment/kustomize-controller"], "status")
	status["replicas"] = float64(2)
	plan, err := install(t.Context(), k, c, Options{PlanOnly: true}, docs)
	if err != nil || plan.Verified || plan.Pending != "waiting for Deployment/kustomize-controller" {
		t.Fatal("accepted an old replica during rollout", plan, err)
	}
	status["conditions"] = []any{object{"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded"}}
	if _, err := install(t.Context(), k, c, Options{}, docs); err == nil || !strings.Contains(err.Error(), "progress deadline") || len(k.created) != 0 {
		t.Fatal("did not stop after a failed rollout", err)
	}
}
