package coreapi

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Application selects an exact package version. Bootstrap resolves the
// platform package, and the controller resolves ordinary workload charts.
type Application struct {
	Namespace string         `yaml:"namespace,omitempty"`
	Package   Package        `yaml:"package"`
	Version   string         `yaml:"version"`
	Digest    string         `yaml:"digest,omitempty"`
	Values    map[string]any `yaml:"values,omitempty"`
}

var chartVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9a-zA-Z.-]+)?$`)

// ValidApplication is shared by the Git reader and the in-cluster controller.
func ValidApplication(name string, pkg Package, version string) bool {
	return ApplicationName(name) && pkg.Valid() && len(version) <= 128 && chartVersion.MatchString(version)
}

// MachineReference distinguishes an omitted placement from an invalid value.
// Resolution uses Machine declarations, independent of cluster membership.
func (a Application) MachineReference() (string, bool) {
	raw, present := a.Values["machine"]
	if !present {
		return "", true
	}
	name, ok := raw.(string)
	return name, ok && Name(name)
}

func (a Application) ValidPlatform() bool {
	return ValidApplication(PlatformName, a.Package, a.Version) &&
		Digest(a.Digest) && len(a.Values) == 0 && a.Namespace == ""
}

const (
	DefinitionInstaller  = "chomage-definition-sync"
	PlatformName         = "chomage"
	WorkloadPrefix       = "chomage-work-"
	DefaultNamespace     = "default"
	IsolatedNamespace    = "isolated"
	ApplicationPrefix    = "chomage-app-"
	ApplicationInstaller = "chomage-release"
	ApplicationLabel     = "chomage.dev/application"
	ApplicationUIDLabel  = "chomage.dev/application-uid"
)

func ValidNamespace(s string) bool {
	return s == "" || ApplicationName(s)
}

// Logical names never select Kubernetes namespaces directly. Dedicated
// editor clients and shared groups occupy disjoint sets of namespaces.
func (a Application) WorkloadNamespace(name string) string {
	switch a.Namespace {
	case IsolatedNamespace:
		return ApplicationNamespace(name)
	case "":
		return WorkloadPrefix + DefaultNamespace
	default:
		return WorkloadPrefix + a.Namespace
	}
}

// Kubernetes binds ServiceAccounts by name. A recreated Application must
// never inherit a grant issued to its predecessor.
func ApplicationAccount(uid string) string { return ApplicationPrefix + uid }

func ValidApplicationAccount(name string) bool {
	uid, ok := strings.CutPrefix(name, ApplicationPrefix)
	return ok && UUID(uid)
}

func ApplicationNamespace(application string) string { return ApplicationPrefix + application }

func ValidateApplications(git *GitOps, applications map[string]Application, registries map[string]Registry, machines map[string]Machine) error {
	groups := map[string]string{}
	for name, r := range registries {
		if !r.validReads() {
			return fmt.Errorf("Registry/%s runtimeRules requires explicit declaration read rules, excluding Keys", name)
		}
		if !Name(name) || !r.Valid() {
			return errors.New("Registry needs a valid name and repository prefix, with apiGroups mapping unused single-label chomage.dev subgroups to relative chart paths")
		}
		for group := range r.APIGroups {
			if groups[group] != "" {
				return fmt.Errorf("API group %s requires exactly one Registry", group)
			}
			groups[group] = name
		}
	}
	if git == nil {
		if len(applications) != 0 {
			return errors.New("applications require a Git repository")
		}
		return nil
	}
	if err := git.validate(); err != nil {
		return err
	}
	providers := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(applications)) {
		a := applications[name]
		if !ValidNamespace(a.Namespace) {
			return fmt.Errorf("application %s requires a namespace of up to 48 lowercase DNS label characters", name)
		}
		if !ValidApplication(name, a.Package, a.Version) {
			return fmt.Errorf("application %s requires a valid package.registry, relative package.name and exact version", name)
		}
		if _, ok := registries[a.Package.Registry].Path(a.Package); !ok {
			return fmt.Errorf("application %s requires a declared package.registry and valid OCI path", name)
		}
		if id := registries[a.Package.Registry].Publisher(a.Package); id != "" {
			if name == PlatformName || providers[id] != "" {
				return fmt.Errorf("delegated package %s requires one ordinary Application", a.Package.Name)
			}
			providers[id] = name
		}
		if name == PlatformName {
			if err := DeliveryPrerequisites(applications, registries); err != nil {
				return err
			}
		}
		if a.Digest != "" && !Digest(a.Digest) {
			return fmt.Errorf("application %s requires a valid SHA-256 manifest digest", name)
		}
		if n, ok := a.MachineReference(); !ok || n != "" {
			if _, exists := machines[n]; !ok || !exists {
				return fmt.Errorf("application %s references an unknown machine", name)
			}
		}
	}
	return nil
}

func PlatformRef(applications map[string]Application, registries map[string]Registry) string {
	a := applications[PlatformName]
	path, ok := registries[a.Package.Registry].Path(a.Package)
	if !a.ValidPlatform() || !ok {
		return ""
	}
	return path + "@" + a.Digest
}

func DeliveryPrerequisites(applications map[string]Application, registries map[string]Registry) error {
	if _, present := applications[PlatformName]; !present {
		return errors.New("installation requires Application/chomage. Run chomage create registry with a pull credential to choose a release, or declare the release version and digest in Git")
	}
	if PlatformRef(applications, registries) == "" {
		return errors.New("bootstrap requires Application chomage with a declared package registry, an exact version, a release digest and no values or namespace")
	}
	return nil
}

// ValidateApplicationChanges protects workloads during a Git edit. Flux
// uninstalls an existing release when its target namespace changes.
func ValidateApplicationChanges(before, after map[string]Application) error {
	for name, app := range after {
		if old, exists := before[name]; exists && old.Namespace != app.Namespace {
			return errors.New("Application placement is immutable. Migrate the workload and data explicitly")
		}
	}
	return nil
}
