package main

import (
	"context"
	"reflect"

	core "k8s.io/api/core/v1"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

type provider struct {
	name string
	catalog.Observation
	chart
}

type chart struct {
	key         chartKey
	definitions []catalog.ApplicationDefinition
}

type chartKey struct {
	registry                       intent.Registry
	pkg                            intent.Package
	version, digest, secretVersion string
}

func synced(obj *unstructured.Unstructured) bool {
	return obj.GetDeletionTimestamp() == nil && source.SyncedBy(obj.Object, intent.PlatformName, intent.DefaultSync)
}

func (c *reconciler) discover(ctx context.Context, a approvals, app *unstructured.Unstructured) *provider {
	p := &provider{name: app.GetName(), Observation: catalog.Observation{UID: string(app.GetUID()), Generation: app.GetGeneration()}}
	p.Reason = c.chart(ctx, a, app, p)
	return p
}

func (c *reconciler) chart(ctx context.Context, a approvals, app *unstructured.Unstructured, p *provider) string {
	name := app.GetName()
	d := source.Application(app.Object)
	if !synced(app) || !intent.UUID(p.UID) || p.Generation < 1 || !intent.ValidApplication(name, d.Package, d.Version) ||
		!intent.ValidNamespace(d.Namespace) || d.Digest != "" && !intent.Digest(d.Digest) {
		return "InvalidApplication"
	}
	registry := controller.Resource("Registry")
	if c.get(ctx, d.Package.Registry, registry) != nil || !synced(registry) {
		return "RegistryUnavailable"
	}
	r := intent.Registry{Repository: controller.SpecString(registry, "repository"), Credential: controller.SpecString(registry, "credential")}
	spec, _ := registry.Object["spec"].(map[string]any)
	if !intent.ApprovedRegistry(a.registries.Data, d.Package.Registry, r) || spec["credential"] != nil && r.Credential == "" {
		return "RegistryUnapproved"
	}
	path, ok := r.Path(d.Package)
	if !ok || a.providers.Data[name] != path {
		return "ProviderNotApproved"
	}
	p.Path = path
	hr := controller.Resource("HelmRelease")
	if c.get(ctx, name, hr) != nil || !matchesRelease(hr, app, d, r, path) {
		return "WaitingForRelease"
	}
	if d.Digest == "" {
		// A failed install may itself be waiting for this API. A current
		// attempt identifies its chart before the release becomes Ready.
		status, _ := hr.Object["status"].(map[string]any)
		d.Digest, _ = status["lastAttemptedRevisionDigest"].(string)
		generation, found := status["lastAttemptedGeneration"]
		if !found {
			generation = status["observedGeneration"]
		}
		if !intent.Digest(d.Digest) || hr.GetGeneration() < 1 || generation != hr.GetGeneration() {
			return "WaitingForDigest"
		}
	}
	p.Digest = d.Digest
	key := chartKey{registry: r, pkg: d.Package, version: d.Version, digest: d.Digest}
	var user string
	var token []byte
	if r.Credential != "" {
		var secret core.Secret
		if c.get(ctx, intent.ChartSecret(d.Package.Registry), &secret) != nil {
			return "CredentialsUnavailable"
		}
		raw := secret.Data[core.DockerConfigJsonKey]
		defer clear(raw)
		if !controller.BootstrapOwned(&secret) || secret.Labels[instanceLabel] != a.instance ||
			secret.Labels[intent.RegistryCredentialLabel] != r.Credential || secret.Type != core.SecretTypeDockerConfigJson {
			return "CredentialsInvalid"
		}
		user, token, ok = intent.DecodeRegistryLogin(raw, r.Host())
		defer clear(token)
		if !ok {
			return "CredentialsInvalid"
		}
		key.secretVersion = secret.ResourceVersion
	}
	if previous, found := c.cache[name]; found && previous.key == key {
		p.chart = previous
		return ""
	}
	raw, err := c.fetch(ctx, r, d, user, token)
	if err != nil {
		return "ChartVerificationFailed"
	}
	p.key = key
	if len(raw) != 0 {
		selected, err := intent.DistributionCatalog().Extend(map[string][]string{name: raw})
		if err != nil {
			return "InvalidDefinitions"
		}
		p.definitions = selected.ApplicationDefinitions()
		for i := range p.definitions {
			v1.SetDefaults_CustomResourceDefinitionSpec(&p.definitions[i].Spec)
		}
	}
	return ""
}

func matchesRelease(hr, app *unstructured.Unstructured, d intent.Application, r intent.Registry, path string) bool {
	ref := metav1.GetControllerOf(hr)
	spec, _ := hr.Object["spec"].(map[string]any)
	target := d.WorkloadNamespace(app.GetName())
	return hr.GetDeletionTimestamp() == nil && ref != nil && ref.APIVersion == intent.APIVersion("Application") &&
		ref.Kind == "Application" && ref.Name == app.GetName() && ref.UID == app.GetUID() &&
		source.ReconciliationEnabled(spec) && spec["releaseName"] == app.GetName() && spec["serviceAccountName"] == target &&
		spec["storageNamespace"] == target && spec["targetNamespace"] == target && spec["chartRef"] == nil &&
		reflect.DeepEqual(spec["chart"], source.ChartSource(d, r, path))
}
