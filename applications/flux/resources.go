package flux

import (
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Each kind accepted by the instance reader has one namespaced API. The same
// list defines the exact resources Flux may reconcile, excluding /status.
type resourceDefinition struct {
	kind string
	spec kubernetes.Fields
}

func (r resourceDefinition) plural() string {
	if r.kind == "ClusterAccess" {
		return "clusteraccesses"
	}
	if r.kind == "Registry" {
		return "registries"
	}
	return strings.ToLower(r.kind) + "s"
}

func (r resourceDefinition) crd() kubernetes.Object {
	type fields = kubernetes.Fields
	schema := fields{"type": "object", "required": []string{"spec"}, "properties": fields{
		"spec":   r.spec,
		"status": fields{"type": "object", "x-kubernetes-preserve-unknown-fields": true},
	}}
	return kubernetes.Resource("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", r.plural()+".chomage.dev", fields{
		"spec": fields{
			"group": "chomage.dev", "scope": "Namespaced",
			"names":      fields{"kind": r.kind, "plural": r.plural(), "singular": strings.ToLower(r.kind), "listKind": r.kind + "List"},
			"conversion": fields{"strategy": "None"},
			"versions": []fields{{"name": "v1", "served": true, "storage": true,
				"schema": fields{"openAPIV3Schema": schema}, "subresources": fields{"status": fields{}},
			}},
		},
	})
}

func definitions() []resourceDefinition {
	type fields = kubernetes.Fields
	text := fields{"type": "string"}
	object := func(required string, properties fields) fields {
		obj := fields{"type": "object", "properties": properties}
		if required != "" {
			obj["required"] = strings.Fields(required)
		}
		return obj
	}
	peer := object("address publicKey", fields{"address": text, "publicKey": text, "source": text})
	application := func(repository bool) fields {
		properties := fields{
			"package": fields{"type": "string", "pattern": "^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$"},
			"version": fields{"type": "string", "maxLength": 128, "pattern": "^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)(-[0-9a-zA-Z.-]+)?$"},
			"values":  fields{"type": "object", "x-kubernetes-preserve-unknown-fields": true},
		}
		if repository {
			properties["access"] = fields{"type": "string", "enum": []string{"read", "write"}}
			properties["chartDigest"] = fields{"type": "string", "pattern": "^sha256:[a-f0-9]{64}$"}
			return object("package version access chartDigest", properties)
		}
		return object("package version", properties)
	}
	return []resourceDefinition{
		{"Cluster", object("talos kubernetes flux", fields{
			"network": text, "talos": text, "kubernetes": text, "flux": text, "repository": text, "charts": text, "registry": text,
			"operator":      object("", fields{"selfUpdate": fields{"type": "boolean"}}),
			"syncNamespace": text, "workloadNamespace": text,
			"trust": object("", fields{"talosCA": text, "kubernetesCA": text, "systemUID": text, "pending": text, "joining": text}),
		})},
		{"Registry", object("repository", fields{"repository": text, "credential": text})},
		{"Machine", object("address", fields{
			"address": text, "hostname": text, "role": text, "arch": text, "firmware": text,
			"identity":     object("uuid mac disk bytes", fields{"uuid": text, "mac": text, "disk": text, "bytes": fields{"type": "integer", "format": "int64"}}),
			"provisioning": object("", fields{"user": text, "port": fields{"type": "integer", "minimum": 1, "maximum": 65535}, "hostKey": text, "link": text, "adminIPv4": text}),
		})},
		{"RetiredMachine", object("uuid", fields{"uuid": text})},
		{"ClusterMember", object("cluster machine role", fields{"cluster": text, "machine": text, "role": text})},
		{"ClusterAccess", object("cluster networkMember apis", fields{
			"cluster": text, "networkMember": text,
			"apis": fields{
				"type": "array", "minItems": 1, "x-kubernetes-list-type": "set",
				"items": fields{"type": "string", "enum": []string{intent.KubernetesAPI, intent.TalosAPI}},
			},
		})},
		{"Network", object("subnet", fields{"subnet": text})},
		{"NetworkMember", object("network address key", fields{
			"network": text, "machine": text, "address": text, "endpoint": text, "key": text, "relay": fields{"type": "boolean"}, "routes": fields{"type": "array", "items": text},
		})},
		{"Tunnel", object("hub endpoint subnet", fields{"hub": text, "endpoint": text, "subnet": text,
			"operator": peer, "peers": fields{"type": "object", "additionalProperties": peer},
		})},
		{"Key", object("type encrypted", fields{
			"type":      fields{"type": "string", "enum": []string{"age", "registry", "ssh", "known-hosts", "wireguard", "talos"}},
			"encrypted": fields{"type": "string", "pattern": "^YWdlLWVuY3J5cHRpb24ub3JnL3Yx[A-Za-z0-9+/]+={0,2}$"},
		})},
		{"RepositoryApplication", application(true)},
		{"Application", application(false)},
	}
}
