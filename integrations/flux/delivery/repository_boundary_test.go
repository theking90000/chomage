package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func (d *delegation) foreign(ns, kind string) {
	d.live["foreign"] = obj{
		"kind": kind, "metadata": obj{"name": "other", "namespace": ns, "uid": "8476bce0-4b9d-4c64-843c-b5875edb03db"},
		"spec": obj{"serviceAccountName": flux.RepositoryBinding},
	}
}

func TestRepositoryRejectsUnreviewedAuthority(t *testing.T) {
	for _, kind := range []string{"Role", "RoleBinding", "Pod", "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet", "Job", "CronJob", "ReplicationController", "HelmRelease"} {
		t.Run(kind, func(t *testing.T) {
			d := delegated(t, "write")
			d.seed(len(d.objects) - 3) // Grant created, no workload credentials yet.
			d.foreign(clientNS, kind)
			if _, err := d.plan(); !errors.Is(err, errBoundary) || len(d.writes) > 0 {
				t.Fatal("foreign workload or grant can consume a newly created Secret")
			}
		})
	}
	for _, kind := range []string{"Role", "RoleBinding", "Pod", "Kustomization"} {
		t.Run("sync-"+kind, func(t *testing.T) {
			d := delegated(t, "read")
			d.seed(len(d.objects))
			d.foreign("sync", kind)
			if _, err := d.plan(); !errors.Is(err, errBoundary) {
				t.Fatal("foreign consumer of the sync identity passed verification")
			}
		})
	}
	for _, subject := range []obj{
		{"kind": "ServiceAccount", "name": flux.RepositoryBinding, "namespace": "sync"},
		{"kind": "ServiceAccount", "name": flux.RepositoryInstaller, "namespace": clientNS},
		{"kind": "ServiceAccount", "name": "console", "namespace": clientNS},
		{"kind": "User", "name": "system:serviceaccount:" + clientNS + ":console"},
		{"kind": "Group", "name": "system:serviceaccounts:" + clientNS},
	} {
		t.Run("alias-"+field(subject, "name"), func(t *testing.T) {
			d := delegated(t, "write")
			d.bindings = []any{obj{
				"metadata": obj{"namespace": "applications", "name": "alternate"},
				"roleRef":  obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "admin"},
				"subjects": []any{subject},
			}}
			if _, err := d.plan(); !errors.Is(err, errRole) {
				t.Fatal("additional grant in the ordinary namespace")
			}
		})
	}
}

func TestRepositoryRejectsUnverifiedState(t *testing.T) {
	for _, mode := range []string{"gap", "reader-gone", "extra-writer", "credential", "owner", "subject", "digest", "image", "chart-url", "source", "redirect", "managed", "pagination"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "read")
			d.seed(len(d.objects))
			switch mode {
			case "gap":
				delete(d.live, clientGrant)
			case "reader-gone":
				delete(d.live, clientReader)
			case "extra-writer":
				d.live[clientWriter] = serverObject(t, d.expected[clientWriter])
			case "credential":
				child(d.live[clientReader], "data")["repository"] = "changed"
			case "owner":
				child(child(d.live[clientReader], "metadata"), "labels")[flux.InstanceLabel] = "another"
			case "subject":
				d.live[clientGrant]["subjects"].([]any)[0].(obj)["namespace"] = "applications"
			case "digest":
				d.k.config.Applications["console"].Repository.ChartDigest = "sha256:" + strings.Repeat("d", 64)
			case "image":
				child(d.k.config.Applications["console"].Values, "image")["digest"] = "sha256:" + strings.Repeat("d", 64)
			case "chart-url":
				child(d.live[clientChart], "spec")["url"] = "oci://elsewhere.invalid/other"
			case "source":
				child(child(d.live[clientTarget], "spec"), "chartRef")["namespace"] = "other"
			case "redirect":
				child(d.live[clientTarget], "spec")["kubeConfig"] = obj{"secretRef": obj{"name": "foreign"}}
			case "managed":
				child(d.live[clientGrant], "metadata")["managedFields"].([]any)[0].(obj)["manager"] = "another"
			case "pagination":
				d.k.request = func(ctx context.Context, method, path string, data []byte) ([]byte, error) {
					if method == "GET" && strings.HasSuffix(path, "/sync/roles") {
						return encode(t, obj{"apiVersion": rbac, "kind": "RoleList", "metadata": obj{"continue": "next"}, "items": []any{}}), nil
					}
					return d.run(ctx, method, path, data)
				}
			}
			if _, err := d.plan(); err == nil || len(d.writes) != 0 {
				t.Fatal("accepted unverified access or silently changed an existing grant")
			}
		})
	}
}

func TestRepositoryRejectsDormantGrantBeforeCreatingRole(t *testing.T) {
	d := delegated(t, "write")
	p, err := d.plan()
	must(t, err)
	d.k.request = func(ctx context.Context, method, path string, data []byte) ([]byte, error) {
		reply, err := d.run(ctx, method, path, data)
		if method == "POST" && d.writes[len(d.writes)-1] == "create RoleBinding/sync/"+flux.RepositoryBinding {
			// A binding can reference a Role that doesn't exist yet. Creating it
			// grants Secrets access immediately, before our own binding is made.
			d.foreign(clientNS, "RoleBinding")
			d.live["foreign"]["roleRef"] = obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": flux.RepositoryInstaller}
			d.live["foreign"]["subjects"] = []any{obj{"kind": "ServiceAccount", "namespace": clientNS, "name": "default"}}
		}
		return reply, err
	}
	err = d.k.deliverRepository(t.Context(), p, false, &Result{})
	if !errors.Is(err, errBoundary) || d.live["foreign"] == nil || d.live["Role/"+clientNS+"/"+flux.RepositoryInstaller] != nil {
		t.Fatal("foreign binding inherited the new installer Role")
	}
}

func TestRepositoryRechecksBeforeWriter(t *testing.T) {
	for _, mode := range []string{"pending-controller", "pending-pod", "identity", "chart", "binding", "git", "caller"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "write")
			d.seed(len(d.objects) - 2)
			p, err := d.plan()
			must(t, err)
			if key(p.objects[p.first]) != clientWriter {
				t.Fatal("unexpected next change")
			}
			moved := false
			d.k.verifyRevision = func(context.Context) error {
				if moved {
					return errors.New("Git changed")
				}
				return nil
			}
			d.k.verifySource = func(context.Context) error {
				switch mode {
				case "pending-controller":
					d.foreign("sync", "Kustomization")
				case "pending-pod":
					d.foreign(clientNS, "Pod")
				case "identity":
					child(d.live[clientReader], "metadata")["uid"] = d.k.config.Cluster.Trust.SystemUID
				case "chart":
					child(child(d.live[clientChart], "spec"), "ref")["digest"] = "sha256:" + strings.Repeat("d", 64)
				case "binding":
					child(d.live[kustomization], "spec")["targetNamespace"] = "other"
				case "git":
					child(child(d.live[gitRepo], "status"), "artifact")["revision"] = "old"
				case "caller":
					moved = true
				}
				return nil
			}
			if err := d.k.deliverRepository(t.Context(), p, false, &Result{}); err == nil || len(d.writes) != 0 || d.live[clientWriter] != nil {
				t.Fatal("writer issued after evidence changed")
			}
		})
	}
}

func TestRepositoryReadyRequiresBothPinsAndCurrentRevision(t *testing.T) {
	for _, mode := range []string{"artifact", "git", "git-redirect", "missing", "image", "label", "cross-cluster", "version", "generation", "digest"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "write")
			d.seed(len(d.objects))
			p, err := d.plan()
			must(t, err)
			release := d.live[clientHelm]
			conflict := false
			switch mode {
			case "artifact":
				child(child(d.live[clientChart], "status"), "artifact")["revision"] = "sha256:" + strings.Repeat("e", 64)
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
					defer cancel()
					if !errors.Is(d.k.awaitChart(ctx, d.expected[clientChart]), context.DeadlineExceeded) {
						t.Fatal("accepted a different chart digest")
					}
				})
			case "git":
				child(d.live["Kustomization/sync/chomage"], "status")["lastAppliedRevision"] = "old"
			case "git-redirect":
				if waiting, err := d.k.postconditions(t.Context(), oid); err != nil || waiting != "" {
					t.Fatal("expected a verified base before the release wait")
				}
				// Same UID, same Git revision in status. Only the URL changed.
				child(d.live[gitRepo], "spec")["url"] = "ssh://git@elsewhere.invalid/other.git"
				conflict = true
			case "missing":
				delete(d.live, clientHelm)
				conflict = true
			case "image":
				child(child(child(release, "spec"), "values"), "image")["digest"] = "sha256:" + strings.Repeat("e", 64)
				conflict = true
			case "label":
				child(child(release, "metadata"), "labels")[flux.OwnerLabel] = "elsewhere"
				conflict = true
			case "cross-cluster":
				child(release, "spec")["kubeConfig"] = obj{"secretRef": obj{"name": "foreign"}}
				conflict = true
			case "version":
				child(release, "status")["lastAttemptedRevision"] = "1.2.4+bbbbbbbbbbbb"
				conflict = true
			case "generation":
				child(release, "metadata")["generation"] = 2
			case "digest":
				child(release, "status")["lastAttemptedRevisionDigest"] = "sha256:" + strings.Repeat("e", 64)
			}
			pending, err := d.k.repositoryReady(t.Context(), p)
			if conflict != (err != nil) || !conflict && pending == "" || len(d.writes) > 0 {
				t.Fatal("false readiness or misclassified evidence", pending, err)
			}
		})
	}
}
