package coreapi

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	strict "sigs.k8s.io/json"

	"github.com/theking90000/chomage/configuration/catalog"
)

const (
	RuntimeAnnotation = "chomage.dev/runtime-rules"
	ReadPrefix        = "chomage-read-"
	RuntimeLabel      = "chomage.dev/runtime-grant"
)

var ErrRuntimeRules = errors.New("expected explicit get, list or watch rules on declaration resources other than Keys, without subresources or wildcards")
var ErrRuntimeTarget = errors.New("runtime read requires a verified, established declaration API")

// RuntimeRule is the read-only subset of Kubernetes PolicyRule accepted in YAML.
type RuntimeRule struct {
	APIGroups     []string `yaml:"apiGroups" json:"apiGroups"`
	Resources     []string `yaml:"resources" json:"resources"`
	Verbs         []string `yaml:"verbs" json:"verbs"`
	ResourceNames []string `yaml:"resourceNames,omitempty" json:"resourceNames,omitempty"`
}

// Parse requests identically for the CLI and the controllers. Only live,
// established declaration APIs may be granted, never a local schema.
func RuntimeReads(raw string, selected *catalog.Catalog) ([]rbac.PolicyRule, error) {
	var rules []rbac.PolicyRule
	if len(raw) > 16384 {
		return nil, ErrRuntimeRules
	}
	problems, err := strict.UnmarshalStrict([]byte(raw), &rules)
	if err != nil || len(problems) > 0 || rules == nil || len(rules) > 32 {
		return nil, ErrRuntimeRules
	}
	// Limit the expansion evaluated by admission, including repeated entries.
	budget := 2048
	for _, r := range rules {
		budget -= len(r.Resources) * len(r.Verbs) * max(1, len(r.ResourceNames))
		if budget < 0 {
			return nil, ErrRuntimeRules
		}
		if len(r.APIGroups) != 1 || len(r.Resources) == 0 || len(r.Verbs) == 0 || r.NonResourceURLs != nil || r.ResourceNames != nil && len(r.ResourceNames) == 0 {
			return nil, ErrRuntimeRules
		}
		group := r.APIGroups[0]
		if !strings.Contains(group, ".") || len(validation.IsDNS1123Subdomain(group)) != 0 {
			return nil, ErrRuntimeRules
		}
		for _, v := range r.Verbs {
			if v != "get" && v != "list" && v != "watch" {
				return nil, ErrRuntimeRules
			}
		}
		for _, n := range r.ResourceNames {
			if len(validation.IsDNS1123Subdomain(n)) != 0 {
				return nil, ErrRuntimeRules
			}
		}
		for _, resource := range r.Resources {
			if group == Group && resource == "keys" || len(validation.IsDNS1123Label(resource)) != 0 {
				return nil, ErrRuntimeRules
			}
			if selected != nil && !slices.Contains(selected.GroupResources(group), resource) {
				if catalog.ExternalGroup(group) {
					return nil, ErrRuntimeTarget
				}
				return nil, ErrRuntimeRules
			}
		}
	}
	return rules, nil
}

func (r Registry) validReads() bool {
	if r.RuntimeRules == nil {
		return true
	}
	if len(r.RuntimeRules) == 0 {
		return false
	}
	for _, rule := range r.RuntimeRules {
		if rule.ResourceNames != nil && len(rule.ResourceNames) == 0 {
			return false
		}
	}
	raw, _ := json.Marshal(r.RuntimeRules)
	if _, err := RuntimeReads(string(raw), nil); err != nil {
		return false
	}
	return len(r.readIndex()) <= 32768
}

// Each entry is one exact authorization. The delimiters cannot occur in
// validated RBAC identifiers. Admission uses this same bootstrap-owned index.
func (r Registry) readIndex() string {
	var b strings.Builder
	for _, rule := range r.RuntimeRules {
		names := rule.ResourceNames
		if len(names) == 0 {
			names = []string{""}
		}
		for _, res := range rule.Resources {
			for _, verb := range rule.Verbs {
				for _, name := range names {
					b.WriteString("|" + rule.APIGroups[0] + "/" + res + "/" + verb + "/" + name + "|")
					if b.Len() > 32768 {
						return b.String()
					}
				}
			}
		}
	}
	return b.String()
}

// ApprovedReads is called after ApprovedPackage has verified the source
// and its bootstrap-owned admission index. Pending changes to a different
// rule must not withdraw permissions for an unrelated chart.
func ApprovedReads(data map[string]string, registry, raw string) bool {
	rules, err := RuntimeReads(raw, nil)
	return err == nil && allowsReads(data[registry+".reads"], rules)
}

func (r Registry) AllowsReads(rules []rbac.PolicyRule) bool {
	return allowsReads(r.readIndex(), rules)
}

func allowsReads(index string, rules []rbac.PolicyRule) bool {
	for _, r := range rules {
		for _, res := range r.Resources {
			for _, verb := range r.Verbs {
				prefix := "|" + r.APIGroups[0] + "/" + res + "/" + verb + "/"
				if strings.Contains(index, prefix+"|") {
					continue
				}
				if len(r.ResourceNames) == 0 {
					return false
				}
				for _, name := range r.ResourceNames {
					if !strings.Contains(index, prefix+name+"|") {
						return false
					}
				}
			}
		}
	}
	return true
}

// Both the access controller and Application readiness use this exact grant.
func ReadGrant(instance, app, uid, registry string, rules []rbac.PolicyRule) (*rbac.Role, *rbac.RoleBinding) {
	name := ReadPrefix + app
	labels := map[string]string{"chomage.dev/owner": WorkloadOwner, "chomage.dev/instance": instance, RuntimeLabel: "true", ApplicationLabel: app, ApplicationUIDLabel: uid, RegistryLabel: registry}
	meta := metav1.ObjectMeta{Name: name, Namespace: DefaultWorkloads, Labels: labels}
	return &rbac.Role{ObjectMeta: meta, Rules: rules}, &rbac.RoleBinding{
		ObjectMeta: *meta.DeepCopy(), RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: name},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: ApplicationNamespace(app), Name: ApplicationAccount(uid)}},
	}
}
