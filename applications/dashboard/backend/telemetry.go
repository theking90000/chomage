package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

const accountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

type kubeReader struct {
	client *http.Client
	token  string
}

// No kubeconfig, proxy, redirects, impersonation, or executable auth plugins.
// Fetch the projected token anew to follow service-account key rotation.
func inCluster() (kubeReader, error) {
	token, e := os.ReadFile(accountDir + "/token")
	if e != nil || len(bytes.TrimSpace(token)) == 0 {
		return kubeReader{}, errBinding
	}
	defer clear(token)
	ca, e := os.ReadFile(accountDir + "/ca.crt")
	pool := x509.NewCertPool()
	if e != nil || !pool.AppendCertsFromPEM(ca) {
		return kubeReader{}, errBinding
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, DisableCompression: true, IdleConnTimeout: 5 * time.Second, MaxIdleConns: 1, MaxResponseHeaderBytes: 16 << 10}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: noRedirect}
	return kubeReader{client, strings.TrimSpace(string(token))}, nil
}

func (k kubeReader) get(ctx context.Context, path string, value any) bool {
	if !strings.HasPrefix(path, "/api/") {
		path = "/apis/" + path
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://kubernetes.default.svc"+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+k.token)
	req.Header.Set("Accept", "application/json")
	response, err := k.client.Do(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false
	}
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	return err == nil && len(body) <= limit && json.Unmarshal(body, value) == nil
}

type objectMeta struct {
	Name, Namespace, UID, DeletionTimestamp string
	Generation                              int64
}

type fluxObject struct {
	APIVersion, Kind string
	Metadata         objectMeta
	Spec             struct {
		URL, TargetNamespace, Provider      string
		Suspend, RecurseSubmodules          bool
		Ref                                 map[string]string
		SourceRef                           struct{ Kind, Namespace, Name, APIVersion string }
		KubeConfig, ProxySecretRef, Include json.RawMessage
	}
	Status map[string]any
}

func (f fluxObject) live() map[string]any {
	return map[string]any{
		"metadata": map[string]any{"generation": float64(f.Metadata.Generation)},
		"status":   f.Status,
	}
}

func revision(raw, branch string) string {
	id, ok := strings.CutPrefix(raw, branch+"@sha1:")
	if !ok || !oidPattern.MatchString(id) {
		return ""
	}
	return id
}

func (f fluxObject) active(group, kind, namespace, name string) bool {
	m := f.Metadata
	return f.APIVersion == group && f.Kind == kind && m.Namespace == namespace && m.Name == name && m.UID != "" && m.Generation > 0 &&
		m.DeletionTimestamp == "" && !f.Spec.Suspend && f.Spec.KubeConfig == nil && f.Spec.ProxySecretRef == nil
}

// Follow just the same-name, same-namespace GitRepository referenced by the
// named Kustomization. Never follow a kubeconfig, redirect, alternate ref or
// second repository, even when broader external RBAC would permit it.
func (k kubeReader) binding(ctx context.Context, reference string) (grant, gitOpsView, error) {
	const syncGroup = "kustomize.toolkit.fluxcd.io/v1"
	const sourceGroup = "source.toolkit.fluxcd.io/v1"
	ns, name, ok := splitRef(reference)
	if !ok {
		return grant{}, gitOpsView{}, errBinding
	}
	var source, syncer fluxObject
	if !k.get(ctx, syncGroup+"/namespaces/"+ns+"/kustomizations/"+name, &syncer) || !syncer.active(syncGroup, "Kustomization", ns, name) || !coreapi.Name(syncer.Spec.TargetNamespace) {
		return grant{}, gitOpsView{}, errBinding
	}
	ref := syncer.Spec.SourceRef
	if ref.Kind != "GitRepository" || ref.Name != name || ref.Namespace != "" && ref.Namespace != ns || ref.APIVersion != "" && ref.APIVersion != sourceGroup {
		return grant{}, gitOpsView{}, errBinding
	}
	if !k.get(ctx, sourceGroup+"/namespaces/"+ns+"/gitrepositories/"+ref.Name, &source) || !source.active(sourceGroup, "GitRepository", ns, name) {
		return grant{}, gitOpsView{}, errBinding
	}
	spec := source.Spec
	if canonical, err := coreapi.SSHRepository(spec.URL); err != nil || canonical != spec.URL || len(spec.Ref) != 1 || spec.Ref["branch"] != "main" || spec.RecurseSubmodules || spec.Include != nil || spec.Provider != "" && spec.Provider != "generic" {
		return grant{}, gitOpsView{}, errBinding
	}
	g := gitOpsView{Repository: spec.URL, Branch: spec.Ref["branch"], Sync: ns, Workload: syncer.Spec.TargetNamespace}
	artifact, _ := source.Status["artifact"].(map[string]any)
	fetched, _ := artifact["revision"].(string)
	applied, _ := syncer.Status["lastAppliedRevision"].(string)
	g.Desired = revision(fetched, g.Branch)
	g.Applied = revision(applied, g.Branch)
	g.ObservedAt = time.Now().UTC().Format(time.RFC3339)
	a, b := fluxsource.Health(source.live()), fluxsource.HealthAtRevision(syncer.live(), fetched)
	switch {
	case a == fluxsource.Failed || a == fluxsource.Stalled || b == fluxsource.Failed || b == fluxsource.Stalled:
		g.Ready = new(false)
	case a == fluxsource.Ready && b == fluxsource.Ready && g.Desired != "" && fluxsource.RevisionMatches(syncer.live(), syncer.Kind, fetched):
		g.Ready = new(true)
	}
	scope := grant{Reference: reference, Target: g.Workload}
	return scope, g, nil
}

// Read only the named declarations from this editor snapshot. A healthy Flux sync
// or a same-name workload is insufficient evidence of Application readiness.
func (k kubeReader) applications(ctx context.Context, views []applicationView, scope grant, desired map[string]coreapi.Application) {
	syncNS, syncName, ok := splitRef(scope.Reference)
	if !ok || !coreapi.Name(scope.Target) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for i := range views {
		if ctx.Err() != nil || i >= 64 {
			return
		}
		item := &views[i]
		want, ok := desired[item.Name]
		if !ok || !coreapi.Name(item.Name) {
			continue
		}
		path := distribution.APIVersion("Application") + "/namespaces/" + scope.Target + "/applications/" + item.Name
		var live map[string]any
		if !k.get(ctx, path, &live) {
			continue
		}
		meta, _ := live["metadata"].(map[string]any)
		uid, _ := meta["uid"].(string)
		if live["apiVersion"] != distribution.APIVersion("Application") || live["kind"] != "Application" ||
			meta["namespace"] != scope.Target || meta["name"] != item.Name || !coreapi.UUID(uid) ||
			meta["deletionTimestamp"] != nil || !fluxsource.SyncedBy(live, syncName, syncNS) {
			continue
		}
		item.ObservedAt = time.Now().UTC().Format(time.RFC3339)
		if !fluxsource.SameApplication(want, fluxsource.Application(live)) {
			item.State, item.Reason, item.Message = "Unknown", "DeclarationMismatch", "The live declaration differs from Git. Check Flux synchronization"
			continue
		}
		item.State, item.Reason, item.Message = fluxsource.ApplicationStatus(live)
	}
}
