package main

import (
	"context"
	"errors"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/flux/source"
)

// Registry reporting and update discovery share the same live checks.
// The caller clears the returned token immediately after use.
func (c controller) registryAccess(ctx context.Context, registry *object, approved *core.ConfigMap, approvalErr error) (coreapi.Registry, string, []byte, string) {
	var r coreapi.Registry
	if !synced(registry) {
		return r, "", nil, "RegistryOwnershipConflict"
	}
	spec, _ := registry.Object["spec"].(fields)
	r.Repository, _ = spec["repository"].(string)
	r.Credential, _ = spec["credential"].(string)
	if !r.Valid() || spec["credential"] != nil && r.Credential == "" {
		return r, "", nil, "RegistryInvalid"
	}
	name := registry.GetName()
	if status, reason, _ := source.RegistryApproval(approved, approvalErr, name, r); status != "True" || r.Credential == "" {
		return r, "", nil, reason
	}
	key := client.ObjectKey{Namespace: registry.GetNamespace(), Name: coreapi.ChartSecret(name)}
	var secret core.Secret
	if err := c.live.Get(ctx, key, &secret); apierrors.IsNotFound(err) {
		return r, "", nil, "CredentialsMissing"
	} else if err != nil {
		return r, "", nil, "CredentialsReadFailed"
	}
	raw := secret.Data[core.DockerConfigJsonKey]
	defer clear(raw)
	if secret.DeletionTimestamp != nil ||
		secret.Labels["chomage.dev/owner"] != "bootstrap" ||
		secret.Labels["chomage.dev/instance"] != approved.Labels["chomage.dev/instance"] ||
		secret.Labels[coreapi.RegistryCredentialLabel] != r.Credential || secret.Type != core.SecretTypeDockerConfigJson {
		return r, "", nil, "CredentialsInvalid"
	}
	user, token, ok := coreapi.DecodeRegistryLogin(raw, r.Host())
	if !ok {
		return r, "", nil, "CredentialsInvalid"
	}
	return r, user, token, "RegistryApproved"
}

// Bootstrap-managed ConfigMaps and Secrets are get-only dependencies. Recheck
// them even for registries without an UpdatePolicy, writing only transitions.
func (c controller) registryStatus(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	registry := resource("Registry")
	if err := c.live.Get(ctx, req.NamespacedName, registry); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, errors.New("cannot read Registry")
	}
	if registry.GetDeletionTimestamp() != nil {
		return ctrl.Result{}, nil
	}
	var approved core.ConfigMap
	err := c.live.Get(ctx, client.ObjectKey{Namespace: req.Namespace, Name: coreapi.RegistryApprovals}, &approved)
	_, _, token, reason := c.registryAccess(ctx, registry, &approved, err)
	clear(token)
	status, reason, message := source.ConditionFor(reason, req.Name)
	changed, err := source.SetReady(registry, status, reason, message)
	if err != nil {
		return ctrl.Result{}, errors.New("invalid registry status")
	}
	if changed && c.Status().Update(ctx, registry) != nil {
		return ctrl.Result{}, errors.New("cannot write Registry status")
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}
