// Package resources provides access to the shared resource API.
package resources

// Environment gives one child access to the local Resources API.
type Environment struct {
	Kubeconfig []byte `json:"kubeconfig"`
}
