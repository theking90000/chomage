package intent

// KubernetesServerName is the service identity shared by the API servers.
// It is used only for TLS verification. The transport dials private IPs.
const KubernetesServerName = "kubernetes.default.svc"

// ClientAddress selects the installed Talos and Kubernetes API address.
// An enrolled operator must use the private node address, even when a
// missing assignment makes it unavailable. The pinned SSH transfer uses the
// physical machine address. Talos proxy targets use NodeAddress for spokes.
func (c Config) ClientAddress(name string) string {
	if c.Tunnel != nil && c.Tunnel.Operator != nil {
		return c.NodeAddress(name)
	}
	return c.Machines[name].Address
}
