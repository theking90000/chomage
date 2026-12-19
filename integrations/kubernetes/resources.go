// Package kubernetes encodes native resources without a cluster dependency.
package kubernetes

import "encoding/json"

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
