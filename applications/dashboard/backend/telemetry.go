package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

const accountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

type kubeReader struct {
	client *http.Client
	token  string
}

// No kubeconfig, proxy, redirects, impersonation, or executable auth plugins.
// Fetch the projected token anew to follow service-account key rotation.
func inCluster() (kubeReader, error) {
	token, e := smallFile(accountDir, "token", 16<<10, false)
	if e != nil || len(bytes.TrimSpace(token)) == 0 {
		return kubeReader{}, errBinding
	}
	defer clear(token)
	ca, e := smallFile(accountDir, "ca.crt", 256<<10, false)
	pool := x509.NewCertPool()
	if e != nil || !pool.AppendCertsFromPEM(ca) {
		return kubeReader{}, errBinding
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, DisableCompression: true, IdleConnTimeout: 5 * time.Second, MaxIdleConns: 1, MaxResponseHeaderBytes: 16 << 10}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: noRedirect}
	return kubeReader{client, strings.TrimSpace(string(token))}, nil
}

func (k kubeReader) get(ctx context.Context, path string, value any) bool {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://kubernetes.default.svc/apis/"+path, nil)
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
	Status struct {
		Artifact            struct{ Revision string }
		LastAppliedRevision string
		Conditions          []struct {
			Type, Status       string
			ObservedGeneration int64
		}
	}
}

func (f *fluxObject) ready() *bool {
	if f.Spec.Suspend || f.Metadata.Generation < 1 || f.Metadata.DeletionTimestamp != "" {
		return nil
	}
	for _, cond := range f.Status.Conditions {
		if cond.Type == "Ready" && cond.ObservedGeneration == f.Metadata.Generation && (cond.Status == "False" || cond.Status == "True") {
			ready := cond.Status == "True"
			return &ready
		}
	}
	return nil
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
	if !k.get(ctx, syncGroup+"/namespaces/"+ns+"/kustomizations/"+name, &syncer) || !syncer.active(syncGroup, "Kustomization", ns, name) || !intent.Name(syncer.Spec.TargetNamespace) {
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
	if !validRemote(spec.URL) || len(spec.Ref) != 1 || spec.Ref["branch"] != "main" || spec.RecurseSubmodules || spec.Include != nil || spec.Provider != "" && spec.Provider != "generic" {
		return grant{}, gitOpsView{}, errBinding
	}
	g := gitOpsView{Repository: spec.URL, Branch: spec.Ref["branch"], Sync: ns, Workload: syncer.Spec.TargetNamespace}
	g.Desired = revision(source.Status.Artifact.Revision, g.Branch)
	g.Applied = revision(syncer.Status.LastAppliedRevision, g.Branch)
	g.ObservedAt = time.Now().UTC().Format(time.RFC3339)
	a, b := source.ready(), syncer.ready()
	if a != nil && b != nil {
		ready := *a && *b
		g.Ready = &ready
	}
	scope := grant{
		Reference: reference, URL: g.Repository, Target: g.Workload,
		SyncUID: syncer.Metadata.UID, SourceUID: source.Metadata.UID,
		SyncGeneration: syncer.Metadata.Generation, SourceGeneration: source.Metadata.Generation,
	}
	return scope, g, nil
}

type controller struct {
	Kind     string
	Metadata objectMeta
	Spec     struct {
		Replicas                     *int
		ReleaseName, TargetNamespace string
		KubeConfig                   json.RawMessage
	}
	Status struct {
		ObservedGeneration                                                           int64
		UpdatedReplicas, ReadyReplicas, AvailableReplicas                            int
		DesiredNumberScheduled, UpdatedNumberScheduled, NumberReady, NumberAvailable int
	}
}

func (o controller) ready() *bool {
	s := o.Status
	if o.Metadata.Generation <= 0 || s.ObservedGeneration != o.Metadata.Generation || o.Metadata.DeletionTimestamp != "" {
		return nil
	}
	var result bool
	if o.Kind == "DaemonSet" {
		n := s.DesiredNumberScheduled
		if n <= 0 {
			return nil
		}
		result = s.NumberReady >= n && s.UpdatedNumberScheduled >= n && s.NumberAvailable >= n
	} else {
		if o.Spec.Replicas == nil || *o.Spec.Replicas <= 0 {
			return nil
		}
		n := *o.Spec.Replicas
		result = s.ReadyReplicas >= n && s.UpdatedReplicas >= n && (o.Kind != "Deployment" || s.AvailableReplicas >= n)
	}
	return &result
}

func (k kubeReader) controller(ctx context.Context, group, kind, namespace, name string) (controller, bool) {
	var c controller
	if !intent.Name(namespace) || !intent.Name(name) {
		return c, false
	}
	path := group + "/namespaces/" + namespace + "/" + strings.ToLower(kind) + "s/" + name
	if !k.get(ctx, path, &c) || c.Kind != kind || c.Metadata.Namespace != namespace || c.Metadata.Name != name || c.Metadata.DeletionTimestamp != "" {
		return controller{}, false
	}
	return c, true
}

// Names come only from declared applications and their same-namespace releases.
// Controllers with unrelated names need an explicit mapping before this
// dashboard can report them. A release alone never proves workload health.
func (k kubeReader) workloads(ctx context.Context, applications []applicationView, namespace string) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for i := range applications {
		if ctx.Err() != nil || i >= 64 {
			return
		}
		item := &applications[i]
		// Isolated releases do not live in the regular workload namespace.
		// A namesake in that namespace would give misleading health results.
		if item.isolated {
			continue
		}
		name := item.Name
		if release, ok := k.controller(ctx, "helm.toolkit.fluxcd.io/v2", "HelmRelease", namespace, name); ok {
			spec := release.Spec
			if spec.KubeConfig != nil || spec.TargetNamespace != "" && spec.TargetNamespace != namespace {
				continue
			}
			if spec.ReleaseName != "" {
				name = spec.ReleaseName
			}
		}
		var result *bool
		unknown := false
		for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet"} {
			c, ok := k.controller(ctx, "apps/v1", kind, namespace, name)
			if !ok {
				continue
			}
			ready := c.ready()
			if ready == nil {
				unknown = true
				continue
			}
			result = ready
			if !*ready {
				break
			}
		}
		if result != nil && (!*result || !unknown) {
			item.observation = observation{Ready: result, ObservedAt: time.Now().UTC().Format(time.RFC3339)}
		}
	}
}
