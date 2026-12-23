package coreapi

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	DefaultSync       = "chomage-sync"
	DefaultWorkloads  = "chomage-apps"
	OperatorNamespace = "chomage-system"
	EditorNamespace   = "chomage-editor"
	UpdaterNamespace  = "chomage-updater"
)

var credentialNamespace = regexp.MustCompile(`^chomage-key-[0-9a-f]{32}$`)

// KubernetesAccess grants one client a cluster role or explicit namespaced rules.
// The declaration's live UID distinguishes successive holders of the same name.
type KubernetesAccess struct {
	ClusterRole string           `yaml:"clusterRole,omitempty" json:"clusterRole,omitempty"`
	Rules       []KubernetesRule `yaml:"rules,omitempty" json:"rules,omitempty"`
}

type KubernetesRule struct {
	Namespaces []string `yaml:"namespaces" json:"namespaces"`
	APIGroups  []string `yaml:"apiGroups" json:"apiGroups"`
	Resources  []string `yaml:"resources" json:"resources"`
	Verbs      []string `yaml:"verbs" json:"verbs"`
}

// Only the CLI can issue a certificate for this subject. Neither the username
// nor group membership is configurable through the declaration.
func KubernetesUser(uid string) string { return "chomage:access:" + uid }

func ValidClusterRole(role string) bool {
	return role == "view" || role == "cluster-admin"
}

func (a KubernetesAccess) Validate(name string) error {
	if !Name(name) {
		return errors.New("expected a valid KubernetesAccess name")
	}
	if a.ClusterRole != "" {
		if !ValidClusterRole(a.ClusterRole) {
			return errors.New("clusterRole must be view or cluster-admin")
		}
		if a.Rules != nil {
			return errors.New("choose either clusterRole or rules")
		}
		return nil
	}
	if len(a.Rules) == 0 {
		return errors.New("expected clusterRole or at least one namespaced rule")
	}
	for i, r := range a.Rules {
		if err := r.validate(); err != nil {
			return fmt.Errorf("rule %d, %w", i+1, err)
		}
	}
	return nil
}

// KubernetesResources supplies the same choices to validation and the CLI.
func KubernetesResources(group string) []string {
	switch group {
	case "":
		return []string{"pods", "pods/log", "services", "events"}
	case "apps":
		return []string{"deployments", "replicasets", "statefulsets", "daemonsets", "deployments/scale", "statefulsets/scale"}
	case "batch":
		return []string{"jobs", "cronjobs"}
	}
	return nil
}

// Restrict the combinations, not just individual verbs. Arbitrary workload
// writes can run code with a namespace's service accounts and mounted secrets.
func (r KubernetesRule) validate() error {
	if len(r.Namespaces) == 0 || len(r.APIGroups) != 1 || len(r.Resources) == 0 || len(r.Verbs) == 0 {
		return errors.New("provide namespaces, one API group, resources and verbs")
	}
	for i, ns := range r.Namespaces {
		if credentialNamespace.MatchString(ns) && (r.APIGroups[0] != "" || !slices.Equal(r.Resources, []string{"pods"})) {
			return errors.New("a credential namespace allows only Pod observation")
		}
		if len(validation.IsDNS1123Label(ns)) != 0 || strings.HasPrefix(ns, "kube-") ||
			ns == DefaultSync || ns == DefaultWorkloads || ns == OperatorNamespace || ns == EditorNamespace || ns == UpdaterNamespace ||
			slices.Contains(r.Namespaces[:i], ns) {
			return errors.New("expected distinct workload namespaces outside Kubernetes and Chomage system namespaces")
		}
	}
	resources := KubernetesResources(r.APIGroups[0])
	for _, resource := range r.Resources {
		if !slices.Contains(resources, resource) {
			return errors.New("unsupported API group or resource for KubernetesAccess")
		}
		allowed := []string{"get", "list", "watch"}
		if strings.HasSuffix(resource, "/scale") {
			allowed = []string{"get", "patch", "update"}
		}
		for _, verb := range r.Verbs {
			if !slices.Contains(allowed, verb) {
				return fmt.Errorf("%s only supports %s", resource, strings.Join(allowed, ", "))
			}
		}
	}
	return nil
}
