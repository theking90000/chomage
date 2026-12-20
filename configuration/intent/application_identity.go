package intent

import "strings"

// Each application has its own workload boundary. ValidApplication limits
// the application name to 48 characters, so the result fits a DNS label.
const (
	Provisioner              = "chomage-provisioner"
	ApplicationPrefix        = "chomage-app-"
	ApplicationInstallerRole = "chomage-application-installer"
	ApplicationInstaller     = "chomage-release"
	ApplicationLabel         = "chomage.dev/application"
	ApplicationUIDLabel      = "chomage.dev/application-uid"
	ApplicationPullSecret    = "chomage-application-pull"
)

// Kubernetes binds ServiceAccounts by name. A recreated Application must
// never inherit a grant issued to its predecessor.
func ApplicationAccount(uid string) string { return ApplicationPrefix + uid }

func ValidApplicationAccount(name string) bool {
	uid, ok := strings.CutPrefix(name, ApplicationPrefix)
	return ok && UUID(uid)
}

func ApplicationNamespace(application string) string { return ApplicationPrefix + application }
