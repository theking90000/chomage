package coreapi

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// Package names an OCI repository relative to one declared Registry.
type Package struct {
	Registry string `yaml:"registry"`
	Name     string `yaml:"name"`
}

var packagePath = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(/[a-z0-9]+([.-][a-z0-9]+)*)*$`)

func (p Package) Valid() bool {
	return Name(p.Registry) && len(p.Name) <= 255 && packagePath.MatchString(p.Name)
}

// Path joins only validated components. Tags and digests are separate fields.
func (r Registry) Path(p Package) (string, bool) {
	path := r.Repository + "/" + p.Name
	if !r.Valid() || !p.Valid() || !validImagePath(path) {
		return "", false
	}
	return path, true
}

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
	return validRepositoryPrefix(r.Repository) && (r.Credential == "" || Name(r.Credential))
}

var repositoryPrefix = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[1-9][0-9]{0,4})?(/[a-z0-9]+([._-]+[a-z0-9]+)*)*$`)

func validImagePath(repo string) bool {
	return strings.Contains(repo, "/") && validRepositoryPrefix(repo)
}

func validRepositoryPrefix(repo string) bool {
	if len(repo) > 255 || strings.Contains(repo, "..") || !repositoryPrefix.MatchString(repo) {
		return false
	}
	host, _, _ := strings.Cut(repo, "/")
	if _, p, ok := strings.Cut(host, ":"); ok {
		if _, e := strconv.ParseUint(p, 10, 16); e != nil {
			return false
		}
	} else if !strings.Contains(host, ".") && host != "localhost" {
		return false
	}
	return true
}

const (
	RegistryCredentialLabel = "chomage.dev/registry-credential"
	RegistryLabel           = "chomage.dev/registry"
	RegistryApprovals       = "chomage-registries"
)

// A public Registry has an explicit empty credential. Missing approval
// cannot silently downgrade an authenticated source to anonymous access.
func ApprovedRegistry(data map[string]string, name string, r Registry) bool {
	credential, present := data[name+".credential"]
	return present && r.Valid() && data[name] == r.Repository && credential == r.Credential
}

func ChartSecret(name string) string { return "chomage-registry-" + name }

func ValidateRegistryKeys(registries map[string]Registry, keys KeySet) error {
	for _, r := range registries {
		if r.Credential != "" && keys[r.Credential].Type != "registry" {
			return errors.New("Registry.credential must reference a registry Key")
		}
	}
	return nil
}
