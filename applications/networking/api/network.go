// Package networkingapi defines the networking resource contracts.
package networkingapi

const Group = "networking.chomage.dev"

type Network struct {
	Subnet string `yaml:"subnet"`
}

type NetworkMember struct {
	Network  string   `yaml:"network"`
	Machine  string   `yaml:"machine,omitempty"`
	Address  string   `yaml:"address"`
	Endpoint string   `yaml:"endpoint,omitempty"`
	Key      string   `yaml:"key"`
	Relay    bool     `yaml:"relay,omitempty"`
	Routes   []string `yaml:"routes,omitempty" json:",omitempty"`
}

// ClusterAccess permits a management-network peer to connect to selected
// control plane APIs. It conveys no client credentials or API privileges.
type ClusterAccess struct {
	Cluster       string   `yaml:"cluster"`
	NetworkMember string   `yaml:"networkMember"`
	APIs          []string `yaml:"apis"`
}

const (
	KubernetesAPI = "kubernetes"
	TalosAPI      = "talos"
)
