package flux

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	RepositoryNamespace = "chomage-repository"
	RepositoryBinding   = "chomage-repository"
	RepositoryInstaller = "chomage-install"
	RepositoryReader    = "chomage-reader"
	RepositoryWriter    = "chomage-editor"
)

func CheckRepositoryClient(c intent.Config) error {
	if c.GitOps != nil && (c.GitOps.SyncNamespace == RepositoryNamespace || c.GitOps.WorkloadNamespace == RepositoryNamespace) {
		return errors.New("the repository application namespace is reserved")
	}
	name, a, ok := c.RepositoryClient()
	if !ok {
		return nil
	}
	if c.GitOps == nil || name == "default" || name == RepositoryInstaller {
		return errors.New("the repository client requires a separate namespace and a unique runtime identity")
	}
	if _, ok := a.RepositoryImage(); !ok {
		return errors.New("repository image pin required")
	}
	if _, present := a.Values["tolerateControlPlane"]; present {
		if _, ok := a.Values["tolerateControlPlane"].(bool); !ok {
			return errors.New("tolerateControlPlane must be a boolean")
		}
	}
	return nil
}

// RepositoryResources builds a second, isolated Flux target. The release
// account in the ordinary application namespace cannot create a pod in it.
// Never serialize Secret objects to a diagnostic, checkout or annotation.
func RepositoryResources(c intent.Config, reader, writer, knownHosts []byte) ([]kubernetes.Object, error) {
	name, a, requested := c.RepositoryClient()
	if !requested {
		return nil, nil
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if err := CheckRepositoryClient(c); err != nil {
		return nil, err
	}
	if len(reader) == 0 || len(knownHosts) == 0 || (a.Repository.Access == "write") != (len(writer) > 0) {
		return nil, errors.New("repository grant and supplied role keys disagree")
	}
	const ns = RepositoryNamespace
	const group = "rbac.authorization.k8s.io"
	const rbac = group + "/v1"
	syncNS := c.GitOps.SyncNamespace
	type fields = kubernetes.Fields
	type object = kubernetes.Object
	account := func(space, sa string) object {
		return kubernetes.Resource("v1", "ServiceAccount", space, sa, fields{"automountServiceAccountToken": false})
	}
	verbs := []string{"get", "list", "watch", "create", "patch", "update", "delete"}
	read := []string{"get", "list", "watch"}
	namespace := kubernetes.Resource("v1", "Namespace", "", ns, nil)
	namespace.Metadata.Labels = map[string]string{"pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/audit": "restricted"}
	objects := []object{namespace,
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", ns, RepositoryBinding, fields{"spec": fields{
			"interval": "10m0s", "url": strings.TrimSuffix(c.Charts, "/") + "/" + a.Package,
			"ref":           fields{"digest": a.Repository.ChartDigest},
			"layerSelector": fields{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip", "operation": "copy"},
		}}),
		account(ns, name), account(ns, RepositoryInstaller), account(syncNS, RepositoryBinding),
	}
	grant := func(space, role, subjectNS, sa string, rules []fields) {
		objects = append(objects, kubernetes.Resource(rbac, "Role", space, role, fields{"rules": rules}),
			kubernetes.Resource(rbac, "RoleBinding", space, role, fields{
				"roleRef":  fields{"apiGroup": group, "kind": "Role", "name": role},
				"subjects": []fields{{"kind": "ServiceAccount", "namespace": subjectNS, "name": sa}},
			}))
	}
	grant(syncNS, RepositoryBinding, ns, name, []fields{
		{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"gitrepositories"}, "resourceNames": []string{Binding}, "verbs": []string{"get"}},
		{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "resourceNames": []string{Binding}, "verbs": []string{"get"}},
	})
	grant(ns, RepositoryInstaller, ns, RepositoryInstaller, []fields{
		{"apiGroups": []string{""}, "resources": []string{"secrets"}, "verbs": verbs},
		{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
		{"apiGroups": []string{"networking.k8s.io"}, "resources": []string{"networkpolicies"}, "verbs": verbs},
		{"apiGroups": []string{"apps"}, "resources": []string{"replicasets"}, "verbs": read},
		{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": read},
	})
	grant(ns, RepositoryBinding, syncNS, RepositoryBinding, []fields{
		{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": verbs},
	})
	credential := func(role string, key []byte) object {
		enc := base64.StdEncoding.EncodeToString
		return kubernetes.Resource("v1", "Secret", ns, role, fields{"type": "Opaque", "immutable": true,
			"data": fields{"repository": enc([]byte(c.GitOps.Repository)), "identity": enc(key), "known_hosts": enc(knownHosts)}})
	}
	objects = append(objects, credential(RepositoryReader, reader))
	if len(writer) > 0 {
		objects = append(objects, credential(RepositoryWriter, writer))
	}
	patches, err := repositoryTranslation(name, a, syncNS)
	if err != nil {
		return nil, err
	}
	objects = append(objects, kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", syncNS, RepositoryBinding, fields{
		"spec": fields{"interval": "1m0s", "timeout": "2m0s", "path": "./", "patches": patches, "prune": true, "deletionPolicy": "Orphan",
			"serviceAccountName": RepositoryBinding, "targetNamespace": ns,
			"sourceRef": fields{"kind": "GitRepository", "name": Binding}},
	}))
	for i := range objects {
		labels := objects[i].Metadata.Labels
		if labels == nil {
			labels = map[string]string{}
			objects[i].Metadata.Labels = labels
		}
		labels[OwnerLabel] = Owner
		labels[InstanceLabel] = c.Cluster.Trust.SystemUID
	}
	return objects, nil
}

// RepositoryRelease is the public postcondition of the in-cluster mapping.
// Compare its spec to live evidence without reading any rendered workloads.
func RepositoryRelease(c intent.Config) kubernetes.Object {
	name, a, ok := c.RepositoryClient()
	if !ok || c.GitOps == nil {
		return kubernetes.Object{}
	}
	spec := repositorySpec(name, a, c.GitOps.SyncNamespace)
	for _, key := range []string{"resources", "scratchSize"} {
		if v, ok := a.Values[key]; ok {
			spec["values"].(kubernetes.Fields)[key] = v
		}
	}
	return kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", RepositoryNamespace, name, kubernetes.Fields{"spec": spec})
}

// Project reviewed constants only. Permission-bearing fields and credentials
// never come from the original application document.
func repositorySpec(name string, a intent.Application, syncNS string) kubernetes.Fields {
	type fields = kubernetes.Fields
	git := fields{"readerSecret": RepositoryReader, "writerSecret": ""}
	if a.Repository.Access == "write" {
		git["writerSecret"] = RepositoryWriter
	}
	values := fields{"image": a.Values["image"], "binding": syncNS + "/" + Binding, "git": git}
	if tolerate, ok := a.Values["tolerateControlPlane"]; ok {
		values["tolerateControlPlane"] = tolerate
	}
	return fields{"interval": "10m", "releaseName": name, "serviceAccountName": RepositoryInstaller,
		"chartRef": fields{"kind": "OCIRepository", "name": RepositoryBinding},
		"values":   values, "install": fields{"crds": "Skip"}, "upgrade": fields{"crds": "Skip"},
		"driftDetection": fields{"mode": "enabled"}}
}

// Preserve the reviewed inputs except approved sizing fields. Checking the
// remaining spec also rejects newly introduced values before reconciliation.
func repositoryTranslation(name string, a intent.Application, syncNS string) ([]kubernetes.Fields, error) {
	type fields = kubernetes.Fields
	fixed := maps.Clone(a.Values)
	spec := repositorySpec(name, a, syncNS)
	operations := []fields{
		{"op": "test", "path": "/metadata/name", "value": name},
		{"op": "add", "path": "/release", "value": spec},
	}
	for _, key := range []string{"resources", "scratchSize"} {
		if _, ok := fixed[key]; ok {
			operations = append(operations, fields{"op": "move", "from": "/spec/values/" + key, "path": "/release/values/" + key})
			delete(fixed, key)
		}
	}
	operations = append(operations,
		fields{"op": "test", "path": "/spec", "value": fields{"package": a.Package, "version": a.Version, "chartDigest": a.Repository.ChartDigest, "access": a.Repository.Access, "values": fixed}},
		fields{"op": "replace", "path": "/metadata", "value": fields{"name": name}},
		fields{"op": "move", "from": "/release", "path": "/spec"},
		fields{"op": "replace", "path": "/apiVersion", "value": "helm.toolkit.fluxcd.io/v2"},
		fields{"op": "replace", "path": "/kind", "value": "HelmRelease"},
	)
	data, err := json.Marshal(operations)
	if err != nil {
		return nil, errors.New("invalid repository application values")
	}
	return []fields{
		{"target": fields{"group": "helm[.]toolkit[.]fluxcd[.]io", "kind": "HelmRelease"}, "patch": "- {op: test, path: /apiVersion, value: chomage.dev/v1}"},
		{"target": fields{"group": "chomage[.]dev", "version": "v1", "kind": "Cluster|Application|Machine|Network|NetworkMember|ClusterMember|RetiredMachine|Key"},
			"patch": "- {op: remove, path: /spec}\n- {op: add, path: /metadata/annotations, value: {config.kubernetes.io/local-config: \"true\"}}"},
		{"target": fields{"group": "chomage[.]dev", "version": "v1", "kind": "RepositoryApplication"}, "patch": string(data)},
	}, nil
}
