package firewall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/metadata"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
)

type object = map[string]any

func example() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: object{
		"apiVersion": "networking.chomage.dev/v1", "kind": "FirewallRule", "metadata": object{"name": "ingress-office"},
		"spec": object{"machine": "freak1", "protocol": "tcp", "ports": []any{int64(80), int64(443)}, "sources": []any{"0.0.0.0/0"}},
	}}
}

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := server.WithChild(t.Context(), compose.Group{resources.Definitions(definitions), resources.Definitions(policyDefinitions), &inv})
	if result, err := host.Reconcile(ctx); err != nil || result.State != base.Pending {
		t.Fatalf("%+v %v", result, err)
	}
	if result, err := host.Reconcile(ctx); err != nil || result.State != base.Converged {
		t.Fatalf("%+v %v", result, err)
	}
	k, err := resources.ClientFromContext(inv.ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := k.Resource(rules)
	policy := examplePolicy()
	if _, err := k.Resource(policies).Create(ctx, policy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Reject malformed edits before they can replace a working selection.
	valid, err := k.Resource(policies).Get(ctx, policy.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"destination", "pod", "node"} {
		for _, labels := range []object{{"bad label": "yes"}, {"role": "bad value"}} {
			edit := valid.DeepCopy()
			selector := object{"matchLabels": labels}
			spec := edit.Object["spec"].(object)
			switch field {
			case "destination":
				spec["nodeSelector"] = selector
			case "pod":
				spec["sources"] = []any{object{"namespace": "system", "podSelector": selector}}
			case "node":
				spec["sources"] = []any{object{"nodeSelector": selector}}
			}
			if _, err := k.Resource(policies).Update(ctx, edit, metav1.UpdateOptions{}); !apierrors.IsInvalid(err) {
				t.Fatalf("%s accepted %v: %v", field, labels, err)
			}
		}
	}
	policy.SetName("invalid")
	policy.Object["spec"].(object)["nodeSelector"] = object{"matchExpressions": []any{}}
	if _, err := k.Resource(policies).Create(ctx, policy, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("unsupported selector: %v", err)
	}
	policy = examplePolicy()
	policy.SetName("node-source")
	src := object{"nodeSelector": object{"matchLabels": object{"example.org/role": "scraper", "enabled": ""}}}
	policy.Object["spec"].(object)["sources"] = []any{src}
	if _, err := k.Resource(policies).Create(ctx, policy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	policy.SetName("ambiguous")
	src["namespace"] = "default"
	if _, err := k.Resource(policies).Create(ctx, policy, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("ambiguous source: %v", err)
	}
	grant := example()
	grant.SetName("kubelet")
	grant.Object["spec"].(object)["ports"] = []any{int64(10250)}
	if _, err := api.Create(ctx, grant, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("broad kubelet access: %v", err)
	}
	grant.Object["spec"].(object)["sources"] = []any{"10.0.0.1/32", "fd00::1/128"}
	if _, err := api.Create(ctx, grant, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for field, value := range (object{"protocol": "icmp", "sources": []any{"10.0.0.5/24"}, "ports": []any{int64(80), int64(50000)}}) {
		obj := example()
		obj.Object["spec"].(object)[field] = value
		if _, err := api.Create(ctx, obj, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
			t.Fatalf("%s: %v", field, err)
		}
	}
	obj, err := api.Create(ctx, example(), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	obj.Object["spec"].(object)["machine"] = "other"
	if _, err := api.Update(ctx, obj, metav1.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("machine changed: %v", err)
	}
}

const originalID = "12345678-1234-1234-1234-123456789abc"
const replacementID = "abcd0000-1234-1234-1234-123456789abc"

type machine struct {
	replaceOnPreview bool
	id               string
	data             []byte
	writes, previews int
	fail, drift      bool
}

func (m *machine) MachineConfiguration(ctx context.Context, name string) ([]byte, string, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if name != "freak1" || !slices.Equal(md.Get("node"), []string{"10.68.0.3"}) {
		return nil, "", errors.New("wrong machine")
	}
	if m.fail {
		return nil, "", errors.New("unavailable")
	}
	return bytes.Clone(m.data), m.id, nil
}
func (m *machine) Apply(ctx context.Context, data []byte, mode talos.ApplyMode, dry bool) error {
	md, _ := metadata.FromOutgoingContext(ctx)
	if mode != talos.NoReboot || !slices.Equal(md.Get("node"), []string{"10.68.0.3"}) {
		return errors.New("wrong destination or mode")
	}
	if dry {
		m.previews++
		if m.replaceOnPreview {
			m.id = replacementID
		}
		if m.drift {
			m.data = append(m.data, '\n')
		}
	} else {
		m.writes++
		m.data = bytes.Clone(data)
	}
	return nil
}

func TestRuleLifecycle(t *testing.T) {
	baseline, err := talos.Build([]byte(`apiVersion: v1alpha1
kind: NetworkDefaultActionConfig
ingress: block
---
apiVersion: v1alpha1
kind: NetworkRuleConfig
name: chomage-talos
portSelector: {protocol: tcp, ports: [50000]}
ingress: [{subnet: 10.68.0.2/32}]
`))
	if err != nil {
		t.Fatal(err)
	}
	m := &machine{id: originalID, data: bytes.Clone(baseline)}
	node := &unstructured.Unstructured{Object: object{"apiVersion": "v1", "kind": "Node", "metadata": object{"name": "freak1"},
		"status": object{"addresses": []any{object{"type": "ExternalIP", "address": "192.0.2.1"}, object{"type": "InternalIP", "address": "10.68.0.3"}}}}}
	obj := example()
	obj.SetUID("unique")
	obj.SetFinalizers([]string{"other.example/keep"})
	k := fake.NewSimpleDynamicClient(runtime.NewScheme(), node, obj)
	step := func(state base.State, writes int, fail bool) {
		t.Helper()
		result, err := syncRule(t.Context(), k, m, obj, time.Now().Add(time.Minute))
		var getErr error
		obj, getErr = k.Resource(rules).Get(t.Context(), "ingress-office", metav1.GetOptions{})
		if getErr != nil {
			t.Fatal(getErr)
		}

		if (err != nil) != fail || result.State != state || m.writes != writes {
			t.Fatalf("%+v writes=%d error=%v", result, m.writes, err)
		}
	}
	m.fail = true
	step(base.Unknown, 0, true)
	if slices.Contains(obj.GetFinalizers(), finalizer) {
		t.Fatal("unreachable target would prevent deletion")
	}
	m.fail = false
	step(base.Pending, 0, false)
	if !slices.Contains(obj.GetFinalizers(), finalizer) {
		t.Fatal("missing cleanup guard")
	}
	m.drift = true
	step(base.Unknown, 0, true)
	m.drift = false
	step(base.Pending, 1, false)
	if !bytes.Contains(m.data, []byte("chomage-firewall-unique")) || !bytes.Contains(m.data, []byte("0.0.0.0/0")) {
		t.Fatal("missing rule")
	}
	step(base.Converged, 1, false)
	if ready, _, _ := unstructured.NestedBool(obj.Object, "status", "ready"); !ready {
		t.Fatal("missing confirmation")
	}
	obj.Object["spec"].(object)["protocol"] = "udp"
	obj.Object["spec"].(object)["sources"] = []any{"2001:db8::/32"}
	step(base.Pending, 2, false)
	step(base.Converged, 2, false)
	if !bytes.Contains(m.data, []byte("protocol: udp")) || bytes.Contains(m.data, []byte("0.0.0.0/0")) {
		t.Fatal("stale rule")
	}
	now := metav1.Now()
	obj.SetDeletionTimestamp(&now)
	m.fail = true
	step(base.Unknown, 2, true)
	m.fail = false
	step(base.Pending, 3, false)
	if !slices.Contains(obj.GetFinalizers(), finalizer) {
		t.Fatal("released before cleanup confirmed")
	}
	step(base.Pending, 3, false)
	if !slices.Equal(obj.GetFinalizers(), []string{"other.example/keep"}) || !bytes.Equal(m.data, baseline) || m.previews != 5 {
		t.Fatal("cleanup failed or unrelated configuration changed")
	}
}

func TestRuleHardwareReplacement(t *testing.T) {
	ctx := t.Context()
	baseline, err := talos.Build([]byte("apiVersion: v1alpha1\nkind: NetworkDefaultActionConfig\ningress: block\n"))
	if err != nil {
		t.Fatal(err)
	}
	original := &machine{id: originalID, data: bytes.Clone(baseline)}
	replacement := &machine{id: replacementID, data: bytes.Clone(baseline)}
	node := &unstructured.Unstructured{Object: object{"apiVersion": "v1", "kind": "Node", "metadata": object{"name": "freak1"},
		"status": object{"addresses": []any{object{"type": "InternalIP", "address": "10.68.0.3"}}}}}
	obj := example()
	obj.SetUID("unique")
	k := fake.NewSimpleDynamicClient(runtime.NewScheme(), node, obj)
	resource := k.Resource(rules)
	step := func(m *machine, want base.State) {
		t.Helper()
		result, err := syncRule(ctx, k, m, obj, time.Now().Add(time.Minute))
		if err != nil || result.State != want {
			t.Fatalf("expected %v, got %+v: %v", want, result, err)
		}
		saved, err := resource.Get(ctx, obj.GetName(), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		obj = saved
		id, _, _ := unstructured.NestedString(obj.Object, "status", "hardwareUUID")
		if id != originalID || !slices.Contains(obj.GetFinalizers(), finalizer) {
			t.Fatal("lost original machine identity or finalizer")
		}
	}
	step(original, base.Pending)
	original.replaceOnPreview = true
	step(original, base.Blocked)
	if original.writes != 0 {
		t.Fatal("applied after hardware changed during preview")
	}
	original.id, original.replaceOnPreview = originalID, false
	step(original, base.Pending)
	step(original, base.Converged)

	// Same Node, hostname and internal IP, but Talos now reports new hardware.
	step(replacement, base.Blocked)
	now := metav1.Now()
	obj.SetDeletionTimestamp(&now)
	if _, err := resource.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	step(replacement, base.Blocked)
	if replacement.previews != 0 || replacement.writes != 0 || !bytes.Contains(original.data, []byte("chomage-firewall-unique")) {
		t.Fatal("replacement was used to manage the original rule")
	}
	step(original, base.Pending)
	if !bytes.Equal(original.data, baseline) {
		t.Fatal("cleanup failed when original machine returned")
	}
}

func TestRequiresDefaultBlock(t *testing.T) {
	data, err := talos.Build([]byte("apiVersion: v1alpha1\nkind: NetworkDefaultActionConfig\ningress: accept\n"))
	if err != nil {
		t.Fatal(err)
	}
	desired, err := (spec{Protocol: "tcp", Ports: []int64{80}, Sources: []string{"0.0.0.0/0"}}).rule("test")
	if err != nil {
		t.Fatal(err)
	}
	if change, err := talos.EditNetworkRule(data, "test", desired); err == nil || change != nil {
		t.Fatal("applied allow rule on default accept machine")
	}
}

type unreachable struct {
	*machine
	calls int
}

func (m *unreachable) MachineConfiguration(ctx context.Context, name string) ([]byte, string, error) {
	if name == "freak1" {
		return m.machine.MachineConfiguration(ctx, name)
	}
	m.calls++
	<-ctx.Done()
	return nil, "", ctx.Err()
}

func TestUnreachableMachineSharesTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := func(name string) *unstructured.Unstructured {
			return &unstructured.Unstructured{Object: object{"apiVersion": "v1", "kind": "Node", "metadata": object{"name": name},
				"status": object{"addresses": []any{object{"type": "InternalIP", "address": "10.68.0.3"}}}}}
		}
		k := fake.NewSimpleDynamicClient(runtime.NewScheme(), node("freak1"), node("offline"))
		var items []unstructured.Unstructured
		for i := range 21 {
			obj := example()
			obj.SetName(fmt.Sprintf("rule-%d", i))
			obj.SetUID(types.UID(obj.GetName()))
			if i < 20 {
				obj.Object["spec"].(object)["machine"] = "offline"
			}
			if _, err := k.Resource(rules).Create(t.Context(), obj, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			items = append(items, *obj)
		}
		data, err := talos.Build([]byte("apiVersion: v1alpha1\nkind: NetworkDefaultActionConfig\ningress: block\n"))
		if err != nil {
			t.Fatal(err)
		}
		api := &unreachable{machine: &machine{id: originalID, data: data}}
		start := time.Now()
		_, err = syncRules(t.Context(), k, api, items)
		if !errors.Is(err, context.DeadlineExceeded) || api.calls != 1 || time.Since(start) > 15*time.Second {
			t.Fatalf("unreachable machine consumed %v over %d attempts: %v", time.Since(start), api.calls, err)
		}
		healthy, err := k.Resource(rules).Get(t.Context(), items[20].GetName(), metav1.GetOptions{})
		if err != nil || !slices.Contains(healthy.GetFinalizers(), finalizer) {
			t.Fatal("healthy machine starved")
		}
	})
}
