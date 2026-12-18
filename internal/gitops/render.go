// Package gitops compiles application intent into deterministic Git content.
// Nothing in this package has network access or reads credentials.
package gitops

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/internal/intent"
)

type Fields = map[string]any
type Object struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Fields     Fields   `yaml:",inline" json:"-"`
}
type Metadata struct {
	Name        string            `yaml:"name" json:"name"`
	Namespace   string            `yaml:"namespace,omitempty" json:"namespace,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty" json:"labels,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty" json:"annotations,omitempty"`
}

func (o Object) Map() Fields {
	out := Fields{"apiVersion": o.APIVersion, "kind": o.Kind, "metadata": o.Metadata}
	for k, v := range o.Fields {
		out[k] = v
	}
	return out
}
func (o Object) MarshalJSON() ([]byte, error) { return json.Marshal(o.Map()) }
func Resource(api, kind, namespace, name string, fields Fields) Object {
	return Object{APIVersion: api, Kind: kind, Metadata: Metadata{Name: name, Namespace: namespace}, Fields: fields}
}

const HTTPImage = "docker.io/library/busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"
const HTTPMemoryMiB = 16
const Inventory = "chomage-inventory"

func page(s intent.Service) string {
	return "<!doctype html><meta charset=\"utf-8\"><title>Chomage</title><p>" + html.EscapeString(s.Message) + "</p>\n"
}
func HTTPBody(s intent.Service) string { return page(s) }
func Image(s intent.Service) string {
	if s.Image != "" {
		return s.Image
	}
	return HTTPImage
}

func httpApp(c intent.Config, name string, s intent.Service) []Object {
	ns := c.GitOps.WorkloadNamespace
	m := c.Machines[s.Machine]
	labels := map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/managed-by": "chomage"}
	cm := Resource("v1", "ConfigMap", ns, name, Fields{"data": Fields{"index.html": page(s)}})
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(page(s))))
	pod := Fields{
		"automountServiceAccountToken": false, "enableServiceLinks": false,
		"nodeSelector":    Fields{"kubernetes.io/hostname": m.Hostname, "kubernetes.io/arch": m.Arch},
		"securityContext": Fields{"runAsNonRoot": true, "runAsUser": 65532, "runAsGroup": 65532, "seccompProfile": Fields{"type": "RuntimeDefault"}},
		"containers": []Fields{{
			"name": "http", "image": Image(s), "command": []string{"httpd", "-f", "-p", "8080", "-h", "/www"},
			"ports":           []Fields{{"name": "http", "containerPort": 8080}},
			"readinessProbe":  Fields{"httpGet": Fields{"path": "/", "port": "http"}, "periodSeconds": 5},
			"securityContext": Fields{"readOnlyRootFilesystem": true, "allowPrivilegeEscalation": false, "capabilities": Fields{"drop": []string{"ALL"}}},
			"resources":       Fields{"requests": Fields{"cpu": "5m", "memory": fmt.Sprintf("%dMi", HTTPMemoryMiB)}, "limits": Fields{"cpu": "100m", "memory": "32Mi"}},
			"volumeMounts":    []Fields{{"name": "page", "mountPath": "/www", "readOnly": true}},
		}},
		"volumes": []Fields{{"name": "page", "configMap": Fields{"name": name}}},
	}
	if m.Role == "controlplane" {
		pod["tolerations"] = []Fields{{"key": "node-role.kubernetes.io/control-plane", "operator": "Exists", "effect": "NoSchedule"}}
	}
	deployment := Resource("apps/v1", "Deployment", ns, name, Fields{"spec": Fields{
		"replicas": 1, "strategy": Fields{"type": "Recreate"}, "revisionHistoryLimit": 1,
		"selector": Fields{"matchLabels": labels},
		"template": Fields{"metadata": Fields{"labels": labels, "annotations": Fields{"chomage.dev/page": digest}}, "spec": pod},
	}})
	svc := Resource("v1", "Service", ns, name, Fields{"spec": Fields{
		"type": "ClusterIP", "selector": labels, "ports": []Fields{{"name": "http", "port": 80, "targetPort": "http"}},
	}})
	out := []Object{cm, deployment, svc}
	for i := range out {
		out[i].Metadata.Labels = labels
	}
	return out
}

func Applications(c intent.Config) ([]Object, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if c.GitOps == nil {
		return nil, errors.New("no GitOps destination configured")
	}
	inventory := Resource("v1", "ConfigMap", c.GitOps.WorkloadNamespace, Inventory, Fields{"data": Fields{"services": strings.Join(c.ServiceNames(), ",")}})
	out := []Object{inventory}
	for _, name := range c.ServiceNames() {
		s := c.Services[name]
		switch s.Kind {
		case "http":
			out = append(out, httpApp(c, name, s)...)
		default:
			return nil, errors.New("unknown service kind")
		}
	}
	return out, nil
}
func YAML(objects []Object) ([]byte, error) {
	var buf bytes.Buffer
	e := yaml.NewEncoder(&buf)
	e.SetIndent(2)
	for _, o := range objects {
		if err := e.Encode(o); err != nil {
			return nil, errors.New("cannot serialize generated resource")
		}
	}
	if err := e.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
func Render(c intent.Config) ([]byte, error) {
	objects, err := Applications(c)
	if err != nil {
		return nil, err
	}
	return YAML(objects)
}
