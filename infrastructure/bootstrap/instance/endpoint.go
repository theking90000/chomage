package instance

// KubernetesServerName is the service identity shared by the API servers.
// It is used only for TLS verification. The transport dials private IPs.
const KubernetesServerName = "kubernetes.default.svc"
