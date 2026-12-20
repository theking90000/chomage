package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

const dockerKey = ".dockerconfigjson"
const dockerType = "kubernetes.io/dockerconfigjson"

// Only copy a credential from the bootstrap-owned source for this exact
// Registry. Neither application values nor Registry fields name a Secret.
func (p provisioner) registry(ctx context.Context, app *object, pkg intent.Package) (string, string, error) {
	invalid := errors.New("unverified registry binding")
	key := client.ObjectKey{Namespace: app.GetNamespace(), Name: pkg.Registry}
	registry := resource("Registry")
	if err := p.live.Get(ctx, key, registry); err != nil {
		return "", "", err
	}
	syncNS := app.GetLabels()["kustomize.toolkit.fluxcd.io/namespace"]
	if !intent.Name(syncNS) || !fluxsource.SyncedBy(app.Object, intent.PlatformName, syncNS) ||
		!fluxsource.SyncedBy(registry.Object, intent.PlatformName, syncNS) || registry.GetDeletionTimestamp() != nil ||
		!intent.UUID(string(registry.GetUID())) || registry.GetGeneration() < 1 {
		return "", "", invalid
	}
	r := intent.Registry{Repository: specString(registry, "repository"), Credential: specString(registry, "credential")}
	if _, ok := r.Path(pkg); !ok {
		return "", "", invalid
	}
	if spec, _ := registry.Object["spec"].(fields); spec["credential"] != nil && r.Credential == "" {
		return "", "", invalid
	}

	ns := &object{Object: fields{"apiVersion": "v1", "kind": "Namespace"}}
	if err := p.live.Get(ctx, client.ObjectKey{Name: key.Namespace}, ns); err != nil {
		return "", "", err
	}
	trusted := func(o *object) bool {
		credential, ok := o.GetLabels()[intent.RegistryCredentialLabel]
		return ok && credential == r.Credential && managedSource(o) && o.GetLabels()[instanceLabel] == ns.GetLabels()[instanceLabel]
	}
	repo := resource("HelmRepository")
	if err := p.live.Get(ctx, key, repo); err != nil {
		return "", "", err
	}
	spec, _ := repo.Object["spec"].(fields)
	if !managedSource(ns) || !trusted(repo) || !fluxsource.ReconciliationEnabled(spec) ||
		spec["type"] != "oci" || spec["url"] != "oci://"+r.Repository {
		return "", "", invalid
	}
	if r.Credential == "" {
		if _, found := spec["secretRef"]; found {
			return "", "", invalid
		}
		return registryRevision(registry), "", nil
	}
	key.Name = intent.ChartSecret(pkg.Registry)
	ref, _ := spec["secretRef"].(fields)
	if len(ref) != 1 || ref["name"] != key.Name {
		return "", "", invalid
	}
	secret := &object{Object: fields{"apiVersion": "v1", "kind": "Secret"}}
	if err := p.live.Get(ctx, key, secret); err != nil {
		return "", "", err
	}
	if !trusted(secret) || secret.Object["type"] != dockerType {
		return "", "", invalid
	}
	encoded, _, _ := unstructured.NestedString(secret.Object, "data", dockerKey)
	raw, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(raw)
	var login struct {
		Auths map[string]struct{ Auth string }
	}
	if err != nil || json.Unmarshal(raw, &login) != nil || len(login.Auths) != 1 || login.Auths[r.Host()].Auth == "" {
		return "", "", invalid
	}
	return registryRevision(registry), encoded, nil
}
