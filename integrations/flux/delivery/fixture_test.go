package delivery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const oid = "0123456789012345678901234567890123456789"
const revision = "main@sha1:" + oid
const oci = "oci://registry.example.org/product"
const marker = "SYNTHETIC-PRIVATE"

type obj = kubernetes.Fields

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	must(t, err)
	return b
}
func serverObject(t *testing.T, o kubernetes.Object) obj {
	t.Helper()
	raw, err := declared(o)
	must(t, err)
	m := child(raw, "metadata")
	id := sha256.Sum256([]byte(key(o)))
	m["uid"] = fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:16])
	m["resourceVersion"] = "100"
	labels := obj{}
	for k := range o.Metadata.Labels {
		labels["f:"+k] = obj{}
	}
	fields := obj{"f:metadata": obj{"f:labels": labels}}
	for k := range o.Fields {
		tracked := obj{}
		for sub := range child(raw, k) {
			tracked["f:"+sub] = obj{}
		}
		fields["f:"+k] = tracked
	}
	m["managedFields"] = []any{obj{"fieldsType": "FieldsV1", "manager": manager, "operation": "Update", "apiVersion": o.APIVersion, "fieldsV1": fields}}
	if o.Kind == "Namespace" {
		child(m, "labels")["kubernetes.io/metadata.name"] = o.Metadata.Name
		raw["spec"] = obj{"finalizers": []any{"kubernetes"}}
		raw["status"] = obj{"phase": "Active"}
	}
	if fluxKind(o.Kind) {
		m["generation"] = float64(2)
		status := obj{"observedGeneration": float64(2), "conditions": []any{obj{"type": "Ready", "status": "True", "observedGeneration": float64(2)}}}
		raw["status"] = status
		m["finalizers"] = []any{"finalizers.fluxcd.io"}
		spec := child(raw, "spec")
		switch o.Kind {
		case "OCIRepository":
			status["artifact"] = obj{"revision": field(spec, "ref", "digest")}
		case "GitRepository":
			spec["timeout"] = "60s"
			status["artifact"] = obj{"revision": revision}
		case "HelmRepository":
			spec["provider"] = "generic"
			if spec["type"] == "oci" {
				delete(raw, "status")
				delete(m, "finalizers")
			} else {
				status["artifact"] = obj{"revision": "sha256:" + strings.Repeat("a", 64)}
			}
		case "Kustomization":
			spec["force"] = false
			status["lastAppliedRevision"] = revision
			status["lastAttemptedRevision"] = revision
		}
	}
	return raw
}

func policyFiles(t *testing.T, c intent.Config, persistent bool) (string, Grant) {
	t.Helper()
	d := t.TempDir()
	must(t, os.Chmod(d, 0700))
	hosts := []byte("git.example.org ssh-ed25519 synthetic\n")
	must(t, os.WriteFile(filepath.Join(d, "known_hosts"), hosts, 0600))
	must(t, os.WriteFile(filepath.Join(d, "flux"), []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"+marker), 0600))
	g := Grant{
		Expires: time.Now().Add(time.Hour), SystemUID: c.Cluster.Trust.SystemUID, Repository: c.GitOps.Repository, Branch: c.GitOps.Branch,
		Charts: c.Charts, SyncNamespace: c.GitOps.SyncNamespace, WorkloadNamespace: c.GitOps.WorkloadNamespace,
		HostKeysSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(hosts)), MachineUUID: c.Machines["beacon"].Identity.UUID,
	}
	if persistent {
		must(t, os.WriteFile(filepath.Join(d, "delivery.json"), encode(t, g), 0600))
	}
	return d, g
}

type fakeAPI struct {
	t                        *testing.T
	live                     map[string]obj
	expected                 map[string]kubernetes.Object
	bindings, releases, pods []any
	writes                   []string
	incomplete               bool
}

func fixture(t *testing.T, mode string, persistent bool, charts string) (*client, *fakeAPI) {
	t.Helper()
	c := demo(t)
	c.Charts = charts
	if charts == "" {
		c.Applications = nil
	}
	dir, _ := policyFiles(t, c, persistent)
	a, err := loadApproval(c, dir)
	must(t, err)
	t.Cleanup(a.close)
	f := &fakeAPI{t: t, live: map[string]obj{}, expected: map[string]kubernetes.Object{}, bindings: []any{}, releases: []any{}}
	k := &client{config: c, approval: a, revision: oid, command: f.run, verifyRevision: func(context.Context) error { return nil }}
	for _, o := range k.desired() {
		f.expected[key(o)] = o
	}
	if charts == "" {
		withCharts := c
		withCharts.Charts = oci
		for _, o := range flux.BindingResources(withCharts, a.identity, a.knownHosts) {
			if releaseObject(o) {
				f.expected[key(o)] = o
			}
		}
	}
	if mode == "core" {
		c.Charts = ""
		c.Applications = nil
	}
	if mode != "empty" {
		for _, o := range flux.BindingResources(c, a.identity, a.knownHosts) {
			f.live[key(o)] = serverObject(t, o)
		}
	}
	sys := kubernetes.Resource("v1", "Namespace", "", "kube-system", nil)
	f.expected[key(sys)] = sys
	f.live[key(sys)] = obj{"apiVersion": "v1", "kind": "Namespace", "metadata": obj{"name": "kube-system", "uid": c.Cluster.Trust.SystemUID, "resourceVersion": "1"}}
	return k, f
}

func (f *fakeAPI) run(_ context.Context, b []byte, args ...string) ([]byte, error) {
	t := f.t
	if args[0] == "get" && args[1] == "--raw" {
		var items []any
		var api, kind string
		switch args[2] {
		case "/api/v1/namespaces/sync/pods?fieldSelector=spec.serviceAccountName%3Dchomage-reconcile&limit=1", "/api/v1/namespaces/applications/pods?fieldSelector=spec.serviceAccountName%3Dchomage-release&limit=1":
			items, api, kind = append([]any{}, f.pods...), "v1", "PodList"
		case "/apis/rbac.authorization.k8s.io/v1/namespaces/applications/rolebindings":
			items = append([]any{}, f.bindings...)
			for _, o := range f.live {
				if o["kind"] == "RoleBinding" && field(o, "metadata", "namespace") == "applications" {
					items = append(items, o)
				}
			}
			api, kind = rbac, "RoleBindingList"
		case "/apis/helm.toolkit.fluxcd.io/v2/namespaces/applications/helmreleases?limit=1":
			items, api, kind = f.releases, "helm.toolkit.fluxcd.io/v2", "HelmReleaseList"
		default:
			t.Fatal("unexpected list", args)
		}
		meta := obj{}
		if f.incomplete {
			meta["continue"] = "more"
		}
		return encode(t, obj{"items": items, "apiVersion": api, "kind": kind, "metadata": meta}), nil
	}
	if !slices.Contains(args, "--show-managed-fields") || !slices.Contains(args, "--output=json") {
		t.Fatal("missing ownership evidence")
	}
	if args[0] == "create" {
		if !slices.Contains(args, "--field-manager="+manager) || !slices.Contains(args, "--validate=strict") {
			t.Fatal("unverified create")
		}
		var input obj
		must(t, json.Unmarshal(b, &input))
		id := field(input, "kind") + "/" + field(input, "metadata", "namespace") + "/" + field(input, "metadata", "name")
		o, ok := f.expected[id]
		if !ok || f.live[id] != nil {
			t.Fatal("foreign create")
		}
		declared, err := declared(o)
		must(t, err)
		if !reflect.DeepEqual(input, declared) {
			t.Fatal("unexpected manifest")
		}
		f.writes = append(f.writes, "create "+id)
		f.live[id] = serverObject(t, o)
		return encode(t, f.live[id]), nil
	}
	ns := ""
	if i := slices.Index(args, "--namespace"); i >= 0 {
		ns = args[i+1]
	}
	for id, o := range f.expected {
		typ := strings.ToLower(o.Kind)
		if g, _, ok := strings.Cut(o.APIVersion, "/"); ok {
			typ += "." + g
		}
		if args[1] != typ || args[2] != o.Metadata.Name || ns != o.Metadata.Namespace {
			continue
		}
		live := f.live[id]
		switch args[0] {
		case "get":
			if live == nil {
				return nil, nil
			}
			return encode(t, live), nil
		case "patch":
			if !slices.Contains(args, "--type=json") || !slices.Contains(args, "--patch-file=/dev/stdin") || !slices.Contains(args, "--field-manager="+manager) {
				t.Fatal("unexpected patch semantics")
			}
			var patch []obj
			must(t, json.Unmarshal(b, &patch))
			if len(patch) < 3 || !reflect.DeepEqual(patch[:2], conditional(o, live).patch) {
				t.Fatal("missing optimistic concurrency tests")
			}
			if o.Kind == "Role" {
				desired, err := declared(o)
				must(t, err)
				if len(patch) != 4 || !reflect.DeepEqual(patch[2], obj{"op": "test", "path": "/rules", "value": live["rules"]}) ||
					!reflect.DeepEqual(patch[3], obj{"op": "add", "path": "/rules/-", "value": desired["rules"].([]any)[1]}) {
					t.Fatal("wrong role upgrade")
				}
			}
			f.writes = append(f.writes, "patch "+id)
			f.live[id] = serverObject(t, o)
			child(f.live[id], "metadata")["resourceVersion"] = "101"
			return encode(t, f.live[id]), nil
		}
	}
	return nil, errors.New("unexpected command")
}
