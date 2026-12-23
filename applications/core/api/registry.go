package coreapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	strict "sigs.k8s.io/json"

	"github.com/theking90000/chomage/configuration/catalog"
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
	Repository   string            `yaml:"repository"`
	Credential   string            `yaml:"credential,omitempty"`
	RuntimeRules []RuntimeRule     `yaml:"runtimeRules,omitempty"`
	APIGroups    map[string]string `yaml:"apiGroups,omitempty"`
}

// RegistryFromSpec is shared by every reader of live Registry declarations.
// Reject malformed optional fields instead of treating them as absent.
func RegistryFromSpec(spec map[string]any) (Registry, bool) {
	var r Registry
	r.Repository, _ = spec["repository"].(string)
	r.Credential, _ = spec["credential"].(string)
	if _, present := spec["credential"]; present && r.Credential == "" {
		return Registry{}, false
	}
	if raw, present := spec["apiGroups"]; present {
		groups, ok := raw.(map[string]any)
		if !ok {
			return Registry{}, false
		}
		r.APIGroups = make(map[string]string, len(groups))
		for group, chart := range groups {
			r.APIGroups[group], _ = chart.(string)
		}
	}
	if raw, ok := spec["runtimeRules"]; ok {
		data, err := json.Marshal(raw)
		if err != nil {
			return Registry{}, false
		}
		problems, err := strict.UnmarshalStrict(data, &r.RuntimeRules)
		if err != nil || len(problems) != 0 || r.RuntimeRules == nil {
			return Registry{}, false
		}
	}
	return r, r.Valid()
}

func (r Registry) Host() string {
	host, _, _ := strings.Cut(r.Repository, "/")
	return host
}

func (r Registry) Valid() bool {
	if !r.validReads() || len(r.APIGroups) > 64 {
		return false
	}
	for group, chart := range r.APIGroups {
		if !catalog.DelegatableGroup(group) || !packagePath.MatchString(chart) || !validImagePath(r.Repository+"/"+chart) {
			return false
		}
	}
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
	PublisherLabel          = "chomage.dev/api-publisher"
	PublisherPrefix         = "chomage-pub-"
	GroupApprovalPrefix     = "group."
)

var publisherID = regexp.MustCompile("^" + PublisherPrefix + "[a-f0-9]{48}$")

func ValidPublisher(id string) bool { return publisherID.MatchString(id) }

// Publisher names one OCIRepository and the only Flux account allowed to
// apply its delegated definitions. A new source never reuses a stale identity.
func (r Registry) Publisher(p Package) string {
	for _, chart := range r.APIGroups {
		if chart == p.Name {
			hash := sha256.Sum256([]byte(p.Registry + "\x00" + r.Repository + "\x00" + r.Credential + "\x00" + chart))
			return PublisherPrefix + hex.EncodeToString(hash[:24])
		}
	}
	return ""
}

// Approval is the bootstrap-owned ConfigMap projection. The exact declaration
// and its admission indexes change together in one conditional write.
func (r Registry) Approval(name string) map[string]string {
	data := map[string]string{name: r.Repository, name + ".credential": r.Credential}
	if len(r.RuntimeRules) > 0 {
		raw, _ := json.Marshal(r.RuntimeRules)
		data[name+".runtimeRules"] = string(raw)
		data[name+".reads"] = r.readIndex()
	}
	if len(r.APIGroups) > 0 {
		groups, _ := json.Marshal(r.APIGroups)
		data[name+".apiGroups"] = string(groups)
		for group, chart := range r.APIGroups {
			id := r.Publisher(Package{Registry: name, Name: chart})
			data[GroupApprovalPrefix+group] = id
			data[id+".registry"] = name
			data[id+".url"] = "oci://" + r.Repository + "/" + chart
		}
	}
	return data
}

// A public Registry has an explicit empty credential. Missing approval
// cannot silently downgrade an authenticated source to anonymous access.
func ApprovedRegistry(data map[string]string, name string, r Registry) bool {
	if !r.Valid() || !Name(name) || len(r.RuntimeRules) == 0 && (data[name+".runtimeRules"] != "" || data[name+".reads"] != "") || len(r.APIGroups) == 0 && data[name+".apiGroups"] != "" {
		return false
	}
	for key, expected := range r.Approval(name) {
		if got, ok := data[key]; !ok || got != expected {
			return false
		}
	}
	return true
}

// Changing a delegation must not withdraw unrelated installers in the same
// Registry. Verify the approved source and every group for this exact chart.
func ApprovedPackage(data map[string]string, p Package, r Registry) bool {
	if !p.Valid() || !r.Valid() {
		return false
	}
	approved := Registry{Repository: r.Repository, Credential: r.Credential}
	if groups := data[p.Registry+".apiGroups"]; groups != "" && json.Unmarshal([]byte(groups), &approved.APIGroups) != nil {
		return false
	}
	if raw := data[p.Registry+".runtimeRules"]; raw != "" && json.Unmarshal([]byte(raw), &approved.RuntimeRules) != nil {
		return false
	}
	if !ApprovedRegistry(data, p.Registry, approved) {
		return false
	}
	for group, chart := range approved.APIGroups {
		if chart == p.Name && r.APIGroups[group] != chart {
			return false
		}
	}
	for group, chart := range r.APIGroups {
		if chart == p.Name && approved.APIGroups[group] != chart {
			return false
		}
	}
	return true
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
