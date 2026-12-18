// Package kubernetes encodes native resources without a cluster dependency.
package kubernetes

import (
	"bytes"
	"encoding/json"
	"errors"

	"go.yaml.in/yaml/v3"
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
