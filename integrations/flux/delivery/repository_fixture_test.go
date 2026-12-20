package delivery

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	clientNS     = flux.RepositoryNamespace
	clientChart  = "OCIRepository/" + clientNS + "/" + flux.RepositoryBinding
	clientTarget = clientHelm
	clientReader = "Secret/" + clientNS + "/" + flux.RepositoryReader
	clientWriter = "Secret/" + clientNS + "/" + flux.RepositoryWriter
	clientHelm   = "HelmRelease/" + clientNS + "/console"
	clientGrant  = "RoleBinding/" + clientNS + "/" + flux.RepositoryInstaller
)

// Keep the ordinary binding fixture intact. Add the isolated target, its
// namespaced inventories and a controller that observes the tested revision.
type delegation struct {
	*fakeAPI
	k       *client
	writer  []byte
	objects []kubernetes.Object
	state   reconcile.State
	buffers [][]byte
}

func delegated(t *testing.T, access string) *delegation {
	t.Helper()
	k, f := fixture(t, "complete", oci)
	d := &delegation{fakeAPI: f, k: k}
	if access == "write" {
		d.writer = []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nSYNTHETIC-WRITER")
	}
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: strings.TrimPrefix(oci, "oci://")}}
	k.config.Applications["console"] = intent.Application{
		Package: intent.Package{Registry: "packages", Name: "console-chart"}, Version: "1.2.3",
		Repository: &intent.RepositoryGrant{Access: access, ChartDigest: "sha256:" + strings.Repeat("b", 64)},
		Values: obj{
			"image":                obj{"repository": "registry.example.org/product/console", "digest": "sha256:" + strings.Repeat("c", 64)},
			"resources":            obj{"requests": obj{"memory": "32Mi", "cpu": "25m"}},
			"tolerateControlPlane": true,
		},
	}
	d.state.Machines = map[string]reconcile.Machine{"beacon": {
		Ready: true, Healthy: true, Memory: &reconcile.Capacity{AllocatableMiB: 1024, RequestedMiB: 992},
	}}
	var err error
	must(t, k.bindScope())
	d.objects, err = flux.RepositoryResources(k.config, k.credentials.identity, d.writer, k.credentials.knownHosts, nil)
	must(t, err)
	for _, o := range d.objects {
		f.expected[key(o)] = o
	}
	f.expected["Kustomization/sync/"+flux.RepositoryBinding] = kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "sync", flux.RepositoryBinding, nil)
	if access == "read" {
		f.expected[clientWriter] = kubernetes.Resource("v1", "Secret", clientNS, flux.RepositoryWriter, nil)
	}

	k.request = d.run
	t.Cleanup(func() {
		for _, data := range d.buffers {
			if !bytes.Equal(data, make([]byte, len(data))) {
				t.Fatal("Secret request or response bytes left uncleared")
			}
		}
	})
	return d
}

func (d *delegation) plan() (repositoryPlan, error) {
	k, ctx := d.k, d.t.Context()
	if changes, err := k.inspectAll(ctx, k.desired()); err != nil {
		return repositoryPlan{}, err
	} else if len(changes) != 0 {
		d.t.Fatal("unexpected base change")
	}
	return k.planRepository(ctx, d.writer, d.state)
}

func (d *delegation) seed(count int) {
	for _, o := range d.objects[:count] {
		d.live[key(o)] = serverObject(d.t, o)
	}
	if count == len(d.objects) {
		d.release()
	}
}

func (d *delegation) release() {
	live := serverObject(d.t, d.expected[clientHelm])
	meta := child(live, "metadata")
	meta["generation"] = 1

	live["status"] = obj{
		"observedGeneration": 1, "conditions": []any{obj{"type": "Ready", "status": "True", "observedGeneration": 1}},
		"lastAttemptedRevision":       "1.2.3+bbbbbbbbbbbb",
		"lastAttemptedRevisionDigest": "sha256:" + strings.Repeat("b", 64),
	}
	d.live[clientHelm] = live
}

func (d *delegation) run(ctx context.Context, method, path string, data []byte) ([]byte, error) {
	d.public(method + " " + path)
	if method == "GET" {
		if output := d.inventory(path); output != nil {
			return output, nil
		}
	}
	output, err := d.fakeAPI.run(ctx, method, path, data)
	if err == nil && method == "POST" && d.writes[len(d.writes)-1] == "create "+clientTarget {
		d.release()
	}
	if bytes.Contains(data, []byte(`"kind":"Secret"`)) {
		d.buffers = append(d.buffers, data)
	}
	if bytes.Contains(output, []byte(`"kind":"Secret"`)) {
		d.buffers = append(d.buffers, output)
	}
	return output, err
}

func (d *delegation) inventory(path string) []byte {
	base, rest, _ := strings.Cut(path, "/namespaces/")
	ns, resource, _ := strings.Cut(rest, "/")
	if ns != clientNS && ns != "sync" {
		return nil
	}
	api := strings.TrimPrefix(base, "/apis/")
	if base == "/api/v1" {
		api = "v1"
	}
	var kind string
	switch {
	case api == rbac && resource == "roles":
		kind = "Role"
	case api == rbac && resource == "rolebindings":
		kind = "RoleBinding"
	case ns == "sync" && api == "kustomize.toolkit.fluxcd.io/v1" && resource == "kustomizations":
		kind = "Kustomization"
	case ns == "sync" && api == "v1" && resource == "pods?fieldSelector=spec.serviceAccountName%3D"+flux.RepositoryBinding+"&limit=1":
		kind = "Pod"
	case ns == clientNS && strings.HasSuffix(resource, "?limit=1"):
		kind = map[string]string{
			"v1/pods": "Pod", "v1/replicationcontrollers": "ReplicationController",
			"apps/v1/deployments": "Deployment", "apps/v1/replicasets": "ReplicaSet",
			"apps/v1/statefulsets": "StatefulSet", "apps/v1/daemonsets": "DaemonSet",
			"batch/v1/jobs": "Job", "batch/v1/cronjobs": "CronJob",
			"helm.toolkit.fluxcd.io/v2/helmreleases": "HelmRelease",
		}[api+"/"+strings.TrimSuffix(resource, "?limit=1")]
	}
	if kind == "" {
		return nil
	}
	items := []any{}
	for _, o := range d.live {
		if o["kind"] == kind && field(o, "metadata", "namespace") == ns {
			items = append(items, o)
		}
	}
	return encode(d.t, obj{"apiVersion": api, "kind": kind + "List", "metadata": obj{}, "items": items})
}

func (d *delegation) public(text string) {
	d.t.Helper()
	if strings.Contains(text, marker) || strings.Contains(text, "SYNTHETIC-WRITER") || strings.Contains(text, "BEGIN OPENSSH PRIVATE KEY") {
		d.t.Fatal("private key in diagnostics or command arguments")
	}
	for _, raw := range [][]byte{d.k.credentials.identity, d.writer, d.k.credentials.knownHosts} {
		if len(raw) != 0 && (strings.Contains(text, string(raw)) || strings.Contains(text, base64.StdEncoding.EncodeToString(raw))) {
			d.t.Fatal("credentials in diagnostics or command arguments")
		}
	}
}
