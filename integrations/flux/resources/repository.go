package resources

import (
	"encoding/base64"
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
	RepositoryReader    = KeySecret
	RepositoryWriter    = WriterSecret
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

// RepositoryResources builds the separately approved, isolated release. The release
// account in the ordinary application namespace cannot create a pod in it.
// Never serialize Secret objects to a diagnostic, checkout or annotation.
func RepositoryResources(c intent.Config, reader, writer, knownHosts, registryAuth []byte) ([]kubernetes.Object, error) {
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
	objects := []object{namespace}
	if c.Registries[a.Package.Registry].Credential != "" {
		if len(registryAuth) == 0 {
			return nil, errors.New("missing private registry login")
		}
		objects = append(objects, PullSecret(ns, registryAuth))
	}
	objects = append(objects, chartSource(c, ns, RepositoryBinding, a.Package, a.Repository.ChartDigest), account(ns, name), account(ns, RepositoryInstaller))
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
	credential := func(role string, key []byte) object {
		enc := base64.StdEncoding.EncodeToString
		return kubernetes.Resource("v1", "Secret", ns, role, fields{"type": "Opaque", "immutable": true,
			"data": fields{"repository": enc([]byte(c.GitOps.Repository)), "identity": enc(key), "known_hosts": enc(knownHosts)}})
	}
	objects = append(objects, credential(RepositoryReader, reader))
	if len(writer) > 0 {
		objects = append(objects, credential(RepositoryWriter, writer))
	}
	objects = append(objects, RepositoryRelease(c))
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

// RepositoryRelease is installed directly after the separate Git grant.
// Compare its spec to live evidence without reading any rendered workloads.
func RepositoryRelease(c intent.Config) kubernetes.Object {
	name, a, ok := c.RepositoryClient()
	if !ok || c.GitOps == nil {
		return kubernetes.Object{}
	}
	spec := repositorySpec(name, a, c.GitOps.SyncNamespace)
	if registry := c.Registries[a.Package.Registry]; registry.Credential != "" {
		if image, ok := a.RepositoryImage(); ok && strings.HasPrefix(image, registry.Host()+"/") {
			values := maps.Clone(a.Values["image"].(map[string]any))
			values["pullSecrets"] = []string{RegistrySecret}
			spec["values"].(kubernetes.Fields)["image"] = values
		}
	}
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
	return pinnedRelease(name, RepositoryInstaller, RepositoryBinding, values)
}

func chartSource(c intent.Config, ns, name string, pkg intent.Package, digest string) kubernetes.Object {
	path, _ := c.PackagePath(pkg)
	type fields = kubernetes.Fields
	source := fields{
		"interval": "10m0s", "url": "oci://" + path,
		"ref":           fields{"digest": digest},
		"layerSelector": fields{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip", "operation": "copy"},
	}
	if c.Registries[pkg.Registry].Credential != "" {
		source["secretRef"] = fields{"name": RegistrySecret}
	}
	return kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", ns, name, fields{"spec": source})
}

func pinnedRelease(name, installer, source string, values kubernetes.Fields) kubernetes.Fields {
	type fields = kubernetes.Fields
	return fields{"interval": "10m", "releaseName": name, "serviceAccountName": installer,
		"chartRef": fields{"kind": "OCIRepository", "name": source},
		"values":   values, "install": fields{"crds": "Skip"}, "upgrade": fields{"crds": "Skip"},
		"driftDetection": fields{"mode": "enabled"}}
}
