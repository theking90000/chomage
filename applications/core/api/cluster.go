// Package coreapi defines the core resource contracts.
package coreapi

type ClusterSpec struct {
	Network    string         `yaml:"network,omitempty"`
	Operator   OperatorConfig `yaml:"operator,omitempty"`
	Updater    UpdaterConfig  `yaml:"updater,omitempty"`
	Repository string         `yaml:"repository,omitempty"`
	Talos      string         `yaml:"talos"`
	Kubernetes string         `yaml:"kubernetes"`
	Flux       string         `yaml:"flux"`
}

type UpdaterConfig struct {
	Platform bool `yaml:"platform"`
}

type OperatorConfig struct {
	SelfUpdate bool `yaml:"selfUpdate"`
}

type ClusterMember struct {
	Machine string `yaml:"machine"`
	Role    string `yaml:"role"`
}

type RetiredMachine struct {
	UUID string `yaml:"uuid"`
}
