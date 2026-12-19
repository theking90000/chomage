package intent

import (
	"errors"
	"strings"
)

const DefaultRegistry = "ghcr.io/theking90000/chomage"

// Repository is a registry host and path prefix, without a scheme, tag or digest.
type Registry struct {
	Repository string `yaml:"repository"`
	Credential string `yaml:"credential,omitempty"`
}

func (r Registry) Host() string {
	host, _, _ := strings.Cut(r.Repository, "/")
	return host
}

func (r Registry) Valid() bool {
	return validImagePath(r.Repository+"/images/operator") && (r.Credential == "" || Name(r.Credential))
}

func (c Config) PullRegistry() Registry { return c.Registries[c.Registry] }

func (c *Config) resolveRegistry(keys KeySet) error {
	for _, r := range c.Registries {
		if !r.Valid() {
			return errors.New("Registry needs a host and repository prefix without a scheme, tag or digest")
		}
		if r.Credential != "" && keys[r.Credential].Type != "registry" {
			return errors.New("Registry.credential must reference a registry Key")
		}
	}
	if c.Registry == "" {
		if c.OperatorDigest != "" {
			return errors.New("operatorDigest requires Cluster.spec.registry")
		}
		return nil
	}
	r, ok := c.Registries[c.Registry]
	if !ok || c.Charts != "" || c.OperatorImage != "" {
		return errors.New("reference a declared Registry and omit charts and operatorImage")
	}
	c.Charts = "oci://" + r.Repository + "/charts"
	if c.OperatorDigest != "" {
		if !Digest(c.OperatorDigest) {
			return errors.New("operatorDigest must be a sha256 digest")
		}
		c.OperatorImage = r.Repository + "/images/operator@" + c.OperatorDigest
	}
	return nil
}
