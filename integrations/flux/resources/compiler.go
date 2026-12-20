package resources

import (
	"strings"

	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Flux visits files even when their parent directory is filtered. Its
// matcher checks every path component, so explicitly allowing directories
// would also include the non-YAML files inside them.
const ignore = "*\n!*.yaml\n*.yaml/\n.*\n[Kk]ustomization.yaml\n"

func chartRepository(namespace, name, repository, secret string) kubernetes.Object {
	typ := "default"
	if strings.HasPrefix(repository, "oci://") {
		typ = "oci"
	}
	source := kubernetes.Fields{"type": typ, "url": repository, "interval": "10m0s"}
	if secret != "" {
		source["secretRef"] = kubernetes.Fields{"name": secret}
	}
	return kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", namespace, name, kubernetes.Fields{"spec": source})
}
