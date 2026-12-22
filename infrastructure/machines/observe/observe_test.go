package observe

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
)

type fake struct {
	t      *testing.T
	target string
	ts, ks map[string]string
	calls  []string
}

// Keep the recorded fixtures independent of SDK wire representations.
func fixtureKey(kind string) string {
	switch kind {
	case serverQuery:
		return "version --json"
	case firmwareQuery:
		return "ls /sys/firmware"
	case membersQuery:
		return "etcd members"
	}
	return "get " + kind + " --output json"
}
func fixtureResponse(ip, kind string, b []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	switch kind {
	case firmwareQuery:
		return json.Marshal(strings.Fields(string(b)))
	case membersQuery:
		var members []*machine.EtcdMember
		for _, row := range strings.Split(strings.TrimSpace(string(b)), "\n")[1:] {
			f := strings.Fields(row)
			if len(f) != 6 || f[0] != ip {
				return nil, ErrRead
			}
			id, e := strconv.ParseUint(f[1], 16, 64)
			if e != nil {
				return nil, e
			}
			members = append(members, &machine.EtcdMember{Id: id, Hostname: f[2], PeerUrls: []string{f[3]}, ClientUrls: []string{f[4]}, IsLearner: f[5] != "false"})
		}
		return json.Marshal(members)
	}
	return b, nil
}
func (f *fake) talos(_ context.Context, ip string, kind string) ([]byte, error) {
	if ip != f.target {
		f.t.Fatal("unexpected target")
	}
	key := fixtureKey(kind)
	f.calls = append(f.calls, key)
	value, found := f.ts[key]
	if !found {
		f.t.Fatalf("unexpected Talos command %s", key)
	}
	if value == "" {
		return nil, ErrRead
	}
	return fixtureResponse(ip, kind, []byte(value), nil)
}
func (f *fake) kube(_ context.Context, path string) ([]byte, error) {
	f.calls = append(f.calls, path)
	value, found := f.ks[path]
	if !found {
		f.t.Fatalf("unexpected Kubernetes read %s", path)
	}
	if value == "" {
		return nil, ErrRead
	}
	return []byte(value), nil
}

func newFake(t *testing.T) (intent.Config, *fake) {
	t.Helper()
	c, err := intent.Load("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	node := c.Machines["beacon"]
	node.Address = node.Provisioning.Address
	node.Provisioning = nil
	c.Machines["beacon"] = node
	f := &fake{t: t, target: hubIP, ts: map[string]string{}, ks: map[string]string{}}
	resource := func(id, spec string) string {
		return fmt.Sprintf(`{"node":"192.0.2.10","metadata":{"id":%q},"spec":%s}`, id, spec)
	}
	for kind, spec := range map[string]string{
		"systeminformation": `{"uuid":"59e927e5-2450-46c9-8682-07af5d6e0fd8"}`,
		"links":             `{"hardwareAddr":"02:00:00:00:00:10","operationalState":"up"}`,
		"disks":             `{"dev_path":"/dev/vda","size":42949672960,"readonly":false,"cdrom":false}`,
		"systemdisk":        `{"devPath":"/dev/vda"}`,
		"machinetype":       `"controlplane"`,
		"version":           `{"name":"Talos","version":"v1.14.8"}`,
		"hostname":          `{"hostname":"talos-alpha"}`,
		"machinestatus":     `{"stage":"running","status":{"ready":true}}`,
	} {
		f.ts["get "+kind+" --output json"] = resource(kind, spec)
	}
	f.ts["ls /sys/firmware"] = ".\nacpi\ndmi\n"
	f.ts["get services --output json"] = resource("etcd", `{"healthy":true,"running":true}`)
	for _, id := range []string{"STATE", "EPHEMERAL", "ETCD"} {
		f.ts["get volumestatus --output json"] += resource(id, `{"phase":"ready"}`) + "\n"
	}
	f.ts["etcd members"] = "NODE ID HOSTNAME PEER URLS CLIENT URLS LEARNER\n192.0.2.10 123abc talos-alpha https://192.0.2.10:2380 https://192.0.2.10:2379 false\n"
	f.ks["/api/v1/namespaces/kube-system"] = `{"metadata":{"name":"kube-system","uid":"9d1c26df-b04f-4e16-adf5-5bcfaf045d1f"}}`
	f.ks["/version"] = `{"gitVersion":"v1.37.1"}`
	f.ks[nodesPath] = `{"apiVersion":"v1","kind":"NodeList","items":[{"metadata":{"name":"talos-alpha","labels":{"node-role.kubernetes.io/control-plane":""}},"status":{"allocatable":{"memory":"1321076Ki"},"nodeInfo":{"architecture":"amd64","systemUUID":"59e927e5-2450-46c9-8682-07af5d6e0fd8"},"conditions":[{"type":"Ready","status":"True"},{"type":"MemoryPressure","status":"False"},{"type":"DiskPressure","status":"False"},{"type":"PIDPressure","status":"False"}]}}]}`
	f.ks[podsPath] = `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"namespace":"default","name":"example"},"spec":{"nodeName":"talos-alpha","containers":[{"resources":{"requests":{"memory":"1200Mi"}}}]}}]}`
	deployment := func(name string) string {
		return fmt.Sprintf(`{"metadata":{"name":%q,"generation":2,"labels":{"app.kubernetes.io/version":"v2.10.2"}},"spec":{"replicas":1},"status":{"observedGeneration":2,"replicas":1,"availableReplicas":1,"updatedReplicas":1,"readyReplicas":1}}`, name)
	}
	f.ks["/apis/apps/v1/namespaces/flux-system/deployments?limit=100"] = `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[` + deployment("source-controller") + "," + deployment("kustomize-controller") + "]}"
	f.ks["/apis/source.toolkit.fluxcd.io/v1/gitrepositories?limit=100"] = `{"apiVersion":"source.toolkit.fluxcd.io/v1","kind":"GitRepositoryList","items":[]}`
	f.ks["/apis/kustomize.toolkit.fluxcd.io/v1/kustomizations?limit=100"] = `{"apiVersion":"kustomize.toolkit.fluxcd.io/v1","kind":"KustomizationList","items":[]}`
	return c, f
}

func TestDiscover(t *testing.T) {
	c, f := newFake(t)
	d := discover(t.Context(), f, c)
	if p := reconcile.Compare(c, d.State); !p.Converged() || len(d.Issues) > 0 {
		t.Fatal(d, p)
	}
	m := d.State.Machines["beacon"].Memory
	if m == nil || m.RequestedMiB != 1200 || m.AllocatableMiB != 1290 {
		t.Fatal(m)
	}
}

func TestIncompleteReadsNeverConverge(t *testing.T) {
	_, base := newFake(t)
	for _, m := range []map[string]string{base.ts, base.ks} {
		for k := range m {
			t.Run(k, func(t *testing.T) {
				c, f := newFake(t)
				if _, ok := f.ts[k]; ok {
					f.ts[k] = ""
				} else {
					f.ks[k] = ""
				}
				d := discover(t.Context(), f, c)
				if reconcile.Compare(c, d.State).Converged() && len(d.Issues) == 0 {
					t.Fatal("missing read went unreported")
				}
			})
		}
	}
}

func TestNodeReadinessEvidence(t *testing.T) {
	for _, state := range []string{"False", "Unknown"} {
		c, f := newFake(t)
		const path = nodesPath
		f.ks[path] = strings.Replace(f.ks[path], `"Ready","status":"True"`, `"Ready","status":"`+state+`"`, 1)
		d := discover(t.Context(), f, c)
		ready := d.State.Machines["beacon"].Ready
		if (ready == nil) != (state == "Unknown") || ready != nil && *ready {
			t.Fatal("lost node readiness", state)
		}
		if p := reconcile.Compare(c, d.State); p.Converged() || p.AllowsFlux(c, d.State) {
			t.Fatal("unconfirmed node allowed a change", state)
		}
	}
}

func TestWrongSystemStops(t *testing.T) {
	c, f := newFake(t)
	key := "get systeminformation --output json"
	f.ts[key] = strings.Replace(f.ts[key], "59e9", "59e8", 1)
	d := discover(t.Context(), f, c)
	if d.State.Machines["beacon"].Phase != reconcile.Mismatch || len(f.calls) != 1 {
		t.Fatal(f.calls)
	}
}
func TestWrongClusterStops(t *testing.T) {
	c, f := newFake(t)
	f.ks["/api/v1/namespaces/kube-system"] = strings.Replace(f.ks["/api/v1/namespaces/kube-system"], "9d1c", "8d1c", 1)
	d := discover(t.Context(), f, c)
	if d.State.Kubernetes != "" || d.State.Flux.Observed || reconcile.Compare(c, d.State).Converged() {
		t.Fatal(d)
	}
}

func TestMemory(t *testing.T) {
	for s, want := range map[string]int64{"128Mi": 128 << 20, "1.5Gi": 1536 << 20, "1e6": 1000000, "1M": 1000000, "200m": 1, "16": 16, "3Ki": 3072} {
		got, err := memory(s)
		if err != nil || got != want {
			t.Fatal(s, got, err)
		}
	}
	for _, s := range []string{"1GB", "-10Mi", "", "1024Ei", "1e9999", "n/a"} {
		if _, err := memory(s); err == nil {
			t.Fatal(s)
		}
	}
	var p pod
	if err := json.Unmarshal([]byte(`{"spec":{"initContainers":[{"restartPolicy":"Always","resources":{"requests":{"memory":"20Mi"}}},{"resources":{"requests":{"memory":"110Mi"}}}],"containers":[{"resources":{"requests":{"memory":"100Mi"}}}],"overhead":{"memory":"2Mi"}}}`), &p); err != nil {
		t.Fatal(err)
	}
	if got, err := effective(p); err != nil || got != 132<<20 {
		t.Fatal(got, err)
	}
	p.Spec.Resources.Requests = map[string]string{"memory": "140Mi"}
	if got, err := effective(p); err != nil || got != 142<<20 {
		t.Fatal(got, err)
	}
}
func TestAccessRefusesDefaults(t *testing.T) {
	c, _ := newFake(t)
	t.Setenv("TALOSCONFIG", "")
	t.Setenv("KUBECONFIG", "")
	if _, err := InDirectory(c, ""); err == nil {
		t.Fatal("accepted implicit profiles")
	}
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, []byte("users:\n- name: admin\n  user:\n    exec: {command: UNPRINTABLE}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readAccess(path, new(kubeFile)); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") {
		t.Fatal("executable profile or data leak")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := credential(path); err == nil {
		t.Fatal("permissions too broad")
	}
}

func TestFluxNeedsCompletedRollout(t *testing.T) {
	_, f := newFake(t)
	const path = "/apis/apps/v1/namespaces/flux-system/deployments?limit=100"
	healthy := f.ks[path]
	for _, replacement := range []string{
		`"observedGeneration":1`,
		`"observedGeneration":2,"unavailableReplicas":1`,
		`"observedGeneration":2,"conditions":[{"type":"Progressing","status":"False","reason":"ProgressDeadlineExceeded"}]`,
	} {
		f.ks[path] = strings.Replace(healthy, `"observedGeneration":2`, replacement, 1)
		if got := observeFlux(t.Context(), f); !got.Observed || got.SourceReady || !got.KustomizeReady {
			t.Fatal("expected only the source controller to be unready", got)
		}
	}
}

func TestControlPlaneMemoryByMachine(t *testing.T) {
	c := intent.Config{Machines: map[string]intent.Machine{}}
	d := Discovery{State: reconcile.State{Machines: map[string]reconcile.Machine{}}}
	hosts := map[string]string{"a": "cp-one", "b": "cp-two", "c": "cp-three"}
	var nodes []node
	var pods []pod
	for i, name := range []string{"a", "b", "c"} {
		id := fmt.Sprintf("59e927e5-2450-46c9-8682-07af5d6e0fd%d", i)
		c.Machines[name] = intent.Machine{Identity: intent.Identity{UUID: id}, Role: "controlplane"}
		d.State.Machines[name] = reconcile.Machine{Phase: reconcile.Installed, Role: "controlplane"}
		var n node
		n.Metadata.Name = hosts[name]
		n.Status.NodeInfo.SystemUUID = id
		n.Status.Allocatable = map[string]string{"memory": "1Gi"}
		nodes = append(nodes, n)

		var p pod
		p.Metadata.Namespace, p.Metadata.Name = "kube-system", "kube-apiserver-"+hosts[name]
		p.Spec.NodeName = hosts[name]
		request := "384Mi"
		if name == "b" {
			request = "512Mi"
		}
		p.Spec.Containers = []container{{Name: "kube-apiserver", Resources: resources{Requests: map[string]string{"memory": request}}}}
		pods = append(pods, p)
	}
	for _, order := range [][]pod{{pods[1], pods[0], pods[2]}, {pods[2], pods[0], pods[1]}} {
		d.matchNodes(c, hosts, nodes, order, true)
		m := d.ControlPlaneMemory
		if len(d.Issues) > 0 || len(m) != 3 || m["a"]["kube-apiserver"] != "384Mi" || m["b"]["kube-apiserver"] != "512Mi" || m["c"]["kube-apiserver"] != "384Mi" {
			t.Fatal("misattributed memory observations", m, d.Issues)
		}
	}
	d.matchNodes(c, hosts, nodes, append(pods, pods[1]), true)
	if len(d.Issues) != 1 || d.Issues[0].Target != "b" || d.ControlPlaneMemory["b"] != nil {
		t.Fatal("accepted duplicate component evidence")
	}
}
