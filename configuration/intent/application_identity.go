package intent

import "strings"

const (
	WorkloadPrefix       = "chomage-work-"
	DefaultNamespace     = "default"
	IsolatedNamespace    = "isolated"
	ApplicationPrefix    = "chomage-app-"
	ApplicationInstaller = "chomage-release"
	ApplicationLabel     = "chomage.dev/application"
	ApplicationUIDLabel  = "chomage.dev/application-uid"
)

func ValidNamespace(s string) bool {
	return s == "" || Name(s) && len(s) <= 48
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
