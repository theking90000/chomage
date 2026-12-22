package intent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/configuration/catalog"
)

type Get func(ctx context.Context, api, kind, namespace, name string) (map[string]any, error)

// Discover reads only definitions reported by approved providers. An incomplete
// observation leaves unrelated schemas usable by the editor. A grant planner
// needs a complete inventory before interpreting absence as withdrawal.
func Discover(ctx context.Context, get Get) (*catalog.Catalog, error) {
	read := func(name string) (map[string]any, string, error) {
		obj, err := get(ctx, "v1", "ConfigMap", DefaultWorkloads, name)
		if err != nil {
			return nil, "", err
		}
		labels := nestedMap(obj, "metadata", "labels")
		instance, _ := labels["chomage.dev/instance"].(string)
		if labels["chomage.dev/owner"] != "bootstrap" || !UUID(instance) || nestedMap(obj, "metadata")["deletionTimestamp"] != nil {
			return nil, "", fmt.Errorf("unverified ConfigMap/%s", name)
		}
		return nestedMap(obj, "data"), instance, nil
	}
	approved, instance, err := read(catalog.Approvals)
	if err != nil {
		return nil, err
	}
	data, id, err := read(catalog.Observations)
	if err != nil {
		return nil, err
	}
	if id != instance || approved["_instance"] != instance {
		return nil, errors.New("mismatched API provider approvals")
	}
	owners := map[string][]string{}
	var pending error
	for _, name := range slices.Sorted(maps.Keys(approved)) {
		if name == "_instance" {
			continue
		}
		if !Name(name) || name == PlatformName {
			return nil, errors.New("invalid API provider approval")
		}
		var obs catalog.Observation
		raw, _ := data[name].(string)
		if json.Unmarshal([]byte(raw), &obs) != nil || obs.Reason != "Ready" || obs.Path == "" || obs.Path != approved[name] || !UUID(obs.UID) || obs.Generation < 1 || !Digest(obs.Digest) {
			if pending == nil {
				pending = fmt.Errorf("waiting for API discovery for Application/%s", name)
				switch obs.Reason {
				case "DefinitionConflict", "WaitingForRelease", "WaitingForDigest", "WaitingForEstablishment", "RegistryUnavailable", "RegistryUnapproved", "CredentialsUnavailable", "CredentialsInvalid", "ChartVerificationFailed", "InvalidDefinitions", "ProviderNotApproved", "DefinitionWriteUnconfirmed", "ProviderChanged", "InvalidApplication":
					pending = fmt.Errorf("%w (%s)", pending, obs.Reason)
				}
			}
			continue
		}

		definitions, err := observedDefinitions(ctx, get, name, instance, obs)
		if err != nil {
			if pending == nil {
				pending = err
			}
			continue
		}
		if len(definitions) > 0 {
			owners[name] = definitions
		}
	}
	selected, err := DistributionCatalog().Extend(owners)
	if err != nil {
		return nil, err
	}
	return selected, pending
}

func observedDefinitions(ctx context.Context, get Get, name, instance string, obs catalog.Observation) ([]string, error) {
	app, err := get(ctx, APIVersion("Application"), "Application", DefaultWorkloads, name)
	if err != nil {
		return nil, err
	}
	meta := nestedMap(app, "metadata")
	pin, _ := nestedMap(app, "spec")["digest"].(string)
	if meta["uid"] != obs.UID || fmt.Sprint(meta["generation"]) != strconv.FormatInt(obs.Generation, 10) || meta["deletionTimestamp"] != nil || pin != "" && pin != obs.Digest {
		return nil, fmt.Errorf("stale API observation for Application/%s", name)
	}
	var definitions []string
	for _, id := range obs.Definitions {
		if len(validation.IsDNS1123Subdomain(id)) != 0 {
			return nil, errors.New("invalid observed CRD name")
		}
		const api = "apiextensions.k8s.io/v1"
		const kind = "CustomResourceDefinition"
		live, err := get(ctx, api, kind, "", id)
		if err != nil {
			return nil, err
		}
		labels := nestedMap(live, "metadata", "labels")
		ready := map[string]bool{}
		conditions, _ := nestedMap(live, "status")["conditions"].([]any)
		for _, item := range conditions {
			cond, _ := item.(map[string]any)
			typ, _ := cond["type"].(string)
			ready[typ] = cond["status"] == "True"
		}
		if labels["chomage.dev/owner"] != catalog.Owner || labels["chomage.dev/instance"] != instance || labels[ApplicationLabel] != name || labels[ApplicationUIDLabel] != obs.UID || nestedMap(live, "metadata")["deletionTimestamp"] != nil || !ready["Established"] || !ready["NamesAccepted"] {
			return nil, fmt.Errorf("waiting for verified definition %s", id)
		}
		raw, err := json.Marshal(map[string]any{"apiVersion": api, "kind": kind, "metadata": map[string]string{"name": id}, "spec": live["spec"]})
		if err != nil {
			return nil, err
		}
		definitions = append(definitions, string(raw))
	}
	return definitions, nil
}

func nestedMap(obj map[string]any, path ...string) map[string]any {
	for _, key := range path {
		obj, _ = obj[key].(map[string]any)
	}
	return obj
}
