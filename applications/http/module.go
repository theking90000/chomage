// Package httpapp is a small internal HTTP service used for GitOps acceptance tests.
package httpapp

import (
	"crypto/sha256"
	"fmt"
	"html"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const DefaultImage = "docker.io/library/busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"
const MemoryMiB = 16

func page(s intent.Service) string {
	return "<!doctype html><meta charset=\"utf-8\"><title>Chomage</title><p>" + html.EscapeString(s.Message) + "</p>\n"
}
func Body(s intent.Service) string { return page(s) }
func Image(s intent.Service) string {
	if s.Image != "" {
		return s.Image
	}
	return DefaultImage
}

func Objects(c intent.Config, name string, s intent.Service) []kubernetes.Object {
	ns := c.GitOps.WorkloadNamespace
	m := c.Machines[s.Machine]
	labels := map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/managed-by": "chomage"}
	cm := kubernetes.Resource("v1", "ConfigMap", ns, name, kubernetes.Fields{"data": kubernetes.Fields{"index.html": page(s)}})
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(page(s))))
	pod := kubernetes.Fields{
		"automountServiceAccountToken": false, "enableServiceLinks": false,
		"nodeSelector":    kubernetes.Fields{"kubernetes.io/hostname": m.Hostname, "kubernetes.io/arch": m.Arch},
		"securityContext": kubernetes.Fields{"runAsNonRoot": true, "runAsUser": 65532, "runAsGroup": 65532, "seccompProfile": kubernetes.Fields{"type": "RuntimeDefault"}},
		"containers": []kubernetes.Fields{{
			"name": "http", "image": Image(s), "command": []string{"httpd", "-f", "-p", "8080", "-h", "/www"},
			"ports":           []kubernetes.Fields{{"name": "http", "containerPort": 8080}},
			"readinessProbe":  kubernetes.Fields{"httpGet": kubernetes.Fields{"path": "/", "port": "http"}, "periodSeconds": 5},
			"securityContext": kubernetes.Fields{"readOnlyRootFilesystem": true, "allowPrivilegeEscalation": false, "capabilities": kubernetes.Fields{"drop": []string{"ALL"}}},
			"resources":       kubernetes.Fields{"requests": kubernetes.Fields{"cpu": "5m", "memory": fmt.Sprintf("%dMi", MemoryMiB)}, "limits": kubernetes.Fields{"cpu": "100m", "memory": "32Mi"}},
			"volumeMounts":    []kubernetes.Fields{{"name": "page", "mountPath": "/www", "readOnly": true}},
		}},
		"volumes": []kubernetes.Fields{{"name": "page", "configMap": kubernetes.Fields{"name": name}}},
	}
	if m.Role == "controlplane" {
		pod["tolerations"] = []kubernetes.Fields{{"key": "node-role.kubernetes.io/control-plane", "operator": "Exists", "effect": "NoSchedule"}}
	}
	deployment := kubernetes.Resource("apps/v1", "Deployment", ns, name, kubernetes.Fields{"spec": kubernetes.Fields{
		"replicas": 1, "strategy": kubernetes.Fields{"type": "Recreate"}, "revisionHistoryLimit": 1,
		"selector": kubernetes.Fields{"matchLabels": labels},
		"template": kubernetes.Fields{"metadata": kubernetes.Fields{"labels": labels, "annotations": kubernetes.Fields{"chomage.dev/page": digest}}, "spec": pod},
	}})
	svc := kubernetes.Resource("v1", "Service", ns, name, kubernetes.Fields{"spec": kubernetes.Fields{
		"type": "ClusterIP", "selector": labels, "ports": []kubernetes.Fields{{"name": "http", "port": 80, "targetPort": "http"}},
	}})
	out := []kubernetes.Object{cm, deployment, svc}
	for i := range out {
		out[i].Metadata.Labels = labels
	}
	return out
}
