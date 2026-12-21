package main

import (
	"context"
	"encoding/base64"
	"errors"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

const dockerKey = ".dockerconfigjson"
const dockerType = "kubernetes.io/dockerconfigjson"

// Registry status and provisioning use the same live checks. A published
// condition is never authority to copy credentials or grant an installer.
func (p provisioner) inspectRegistry(ctx context.Context, registry *object) (reason, pull string, err error) {
	name := registry.GetName()
	if !fluxsource.SyncedBy(registry.Object, intent.PlatformName, intent.DefaultSync) || registry.GetDeletionTimestamp() != nil ||
		!intent.UUID(string(registry.GetUID())) || registry.GetGeneration() < 1 {
		return "RegistryOwnershipConflict", "", nil
	}
	r := intent.Registry{Repository: specString(registry, "repository"), Credential: specString(registry, "credential")}
	if spec, _ := registry.Object["spec"].(fields); !r.Valid() || spec["credential"] != nil && r.Credential == "" {
		return "RegistryInvalid", "", nil
	}
	key := client.ObjectKey{Namespace: registry.GetNamespace(), Name: intent.RegistryApprovals}
	var approvals core.ConfigMap
	err = p.live.Get(ctx, key, &approvals)
	status, reason, _ := fluxsource.RegistryApproval(&approvals, err, name, r)
	if status != "True" {
		return reason, "", client.IgnoreNotFound(err)
	}
	ns := &object{Object: fields{"apiVersion": "v1", "kind": "Namespace"}}
	if err := p.live.Get(ctx, client.ObjectKey{Name: key.Namespace}, ns); err != nil {
		return "ApprovalReadFailed", "", err
	}
	if !managedSource(ns) || !managedSource(&approvals) || approvals.Labels[instanceLabel] != ns.GetLabels()[instanceLabel] {
		return "ApprovalOwnershipConflict", "", nil
	}
	if r.Credential == "" {
		return reason, "", nil
	}
	key.Name = intent.ChartSecret(name)
	secret := &object{Object: fields{"apiVersion": "v1", "kind": "Secret"}}
	if err := p.live.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return "CredentialsMissing", "", nil
		}
		return "CredentialsReadFailed", "", err
	}
	if !managedSource(secret) || secret.GetLabels()[instanceLabel] != approvals.Labels[instanceLabel] ||
		secret.GetLabels()[intent.RegistryCredentialLabel] != r.Credential || secret.Object["type"] != dockerType {
		return "CredentialsInvalid", "", nil
	}
	data, _ := secret.Object["data"].(fields)
	encoded, _ := data[dockerKey].(string)
	raw, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(raw)
	_, token, ok := intent.DecodeRegistryLogin(raw, r.Host())
	clear(token)
	if err != nil || !ok {
		return "CredentialsInvalid", "", nil
	}
	return reason, encoded, nil
}

// The bootstrap-owned approval and login are get-only dependencies. Poll
// their exact names even for registries with no Applications yet.
func (p provisioner) registryStatus(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	err := runOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		registry := resource("Registry")
		if err := p.live.Get(ctx, key, registry); err != nil || registry.GetDeletionTimestamp() != nil {
			return diagnostic("read-registry", client.IgnoreNotFound(err))
		}
		reason, _, readErr := p.inspectRegistry(ctx, registry)
		status, reason, message := fluxsource.ConditionFor(reason, key.Name)
		if err := ready(ctx, p.Client, registry, status, reason, message); err != nil {
			return err
		}
		return diagnostic("verify-registry", readErr)
	})
	if err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (p provisioner) registry(ctx context.Context, app *object, pkg intent.Package) (string, string, error) {
	key := client.ObjectKey{Namespace: app.GetNamespace(), Name: pkg.Registry}
	registry := resource("Registry")
	if err := p.live.Get(ctx, key, registry); err != nil {
		return "", "", err
	}
	r := intent.Registry{Repository: specString(registry, "repository"), Credential: specString(registry, "credential")}
	if _, ok := r.Path(pkg); !ok || !fluxsource.SyncedBy(app.Object, intent.PlatformName, intent.DefaultSync) {
		return "", "", errors.New("unverified registry binding")
	}
	reason, pull, err := p.inspectRegistry(ctx, registry)
	if err != nil {
		return "", "", err
	}
	if reason != "RegistryApproved" {
		return "", "", errors.New(reason)
	}
	return registryRevision(registry), pull, nil
}
