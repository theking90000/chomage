package source

import (
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/applications/core/api"
)

// RegistryApproval checks the bootstrap decision, independently of credential
// availability. A failed read is never evidence that approval was withheld.
func RegistryApproval(approved *core.ConfigMap, err error, pkg coreapi.Package, registry coreapi.Registry) (status, reason, message string) {
	switch {
	case apierrors.IsNotFound(err):
		reason = "RegistryUnapproved"
	case err != nil || approved == nil:
		reason = "ApprovalReadFailed"
	case approved.DeletionTimestamp != nil || approved.Labels["chomage.dev/owner"] != "bootstrap" || !coreapi.UUID(approved.Labels["chomage.dev/instance"]):
		reason = "ApprovalOwnershipConflict"
	case pkg.Name == "" && !coreapi.ApprovedRegistry(approved.Data, pkg.Registry, registry),
		pkg.Name != "" && !coreapi.ApprovedPackage(approved.Data, pkg, registry):
		reason = "RegistryUnapproved"
	default:
		reason = "RegistryApproved"
	}
	return ConditionFor(reason, pkg.Registry)
}

// Use the same safe descriptions when writing conditions and when presenting
// them outside the cluster. Never relay arbitrary condition text or API errors.
type diagnosis struct{ state, message string }

var registryReasons = map[string]diagnosis{
	"RegistryApproved":          {"Ready", "Bootstrap approved this registry"},
	"RegistryUnapproved":        {"Blocked", "Bootstrap approval required. Review the registry and run chomage"},
	"ApprovalOwnershipConflict": {"Blocked", "Verify ownership of ConfigMap/chomage-registries before running chomage"},
	"ApprovalReadFailed":        {"Unknown", "Cannot read ConfigMap/chomage-registries. Retrying"},
	"RegistryReadFailed":        {"Unknown", "Cannot read the registry. Retrying"},
	"RegistryNotFound":          {"Blocked", "Check the registry declaration and Flux sync"},
	"RegistryInvalid":           {"Blocked", "Check the registry repository and credential reference"},
	"RegistryOwnershipConflict": {"Blocked", "Verify Flux ownership of the registry"},
	"CredentialsMissing":        {"Blocked", "Run chomage to supply the approved pull credential"},
	"CredentialsInvalid":        {"Blocked", "Check the registry login and run chomage to reconcile it"},
	"CredentialsReadFailed":     {"Unknown", "Cannot verify the registry login. Retrying"},
}

var applicationReasons = map[string]diagnosis{
	"WaitingForPackage":            {"Progressing", "Waiting for Flux to resolve the selected chart"},
	"PackageOwnershipConflict":     {"Blocked", "Verify ownership of the Application package source"},
	"PackageUnavailable":           {"Unknown", "Check the package OCIRepository and Registry approval"},
	"IsolationRequired":            {"Blocked", "This chart requires isolation. Remove the shared namespace selection before installation"},
	"InvalidPackageRequirements":   {"Blocked", "Check the chart's isolation and runtime read annotations"},
	"RuntimeAccessDenied":          {"Blocked", "Review the requested reads and the approved Registry runtime rules"},
	"WaitingForRuntimeWithdrawal":  {"Progressing", "Waiting for the previous runtime grant to be withdrawn"},
	"RuntimeAccessUnknown":         {"Unknown", "Cannot verify the Application runtime grant. Retrying"},
	"WaitingForRuntimeAccess":      {"Progressing", "Waiting for established declaration APIs and the approved runtime grant"},
	"WaitingForInstaller":          {"Progressing", "Waiting for the access controller to reconcile the workload installer"},
	"WaitingForDefinitions":        {"Progressing", "Waiting for Flux to reconcile the chart's resource definitions"},
	"DefinitionOwnershipConflict":  {"Blocked", "Verify ownership of the Application's definition source and Kustomization"},
	"DefinitionsUnavailable":       {"Unknown", "Cannot reconcile the definition source or Kustomization. Retrying"},
	"DefinitionsFailed":            {"Failed", "Inspect the Application's definition source and Kustomization conditions"},
	"ApplicationOwnershipConflict": {"Blocked", "Verify Flux ownership of the Application"},
	"InvalidApplication":           {"Blocked", "Check the Application package, namespace, version and digest"},
	"InvalidPackage":               {"Blocked", "Check the package path and registry repository"},
	"InvalidMachineReference":      {"Blocked", "Check spec.values.machine"},
	"MachineReadFailed":            {"Unknown", "Cannot read the referenced Machine. Retrying"},
	"MachineNotFound":              {"Blocked", "Check the referenced Machine and Flux sync"},
	"MachineTerminating":           {"Blocked", "The referenced Machine is being deleted. Check spec.values.machine"},
	"InstallerReadFailed":          {"Unknown", "Cannot read the installer ServiceAccount. Retrying"},
	"InstallerOwnershipConflict":   {"Blocked", "Verify ownership of the installer ServiceAccount"},
	"ReleasePlacementConflict":     {"Blocked", "The HelmRelease uses a different namespace or installer. Review data migration before reinstalling"},
	"ReleaseReadFailed":            {"Unknown", "Cannot read the HelmRelease. Retrying"},
	"ReleaseWriteUnconfirmed":      {"Unknown", "Cannot confirm the HelmRelease write. Rechecking before retry"},
	"ReleaseRejected":              {"Failed", "HelmRelease write rejected. Check admission and installer permissions"},
	"ReleaseNameConflict":          {"Blocked", "Verify ownership of the same-name HelmRelease"},
	"Terminating":                  {"Progressing", "Waiting for HelmRelease deletion"},
	"WaitingForHelm":               {"Progressing", "Waiting for Flux to deploy the selected chart"},
	"ReleaseStalled":               {"Failed", "Helm reconciliation stalled. Inspect the HelmRelease conditions"},
	"ReleaseNotReady":              {"Failed", "Helm reconciliation failed. Inspect the HelmRelease conditions"},
	"ReleaseReady":                 {"Ready", "Flux reports the selected HelmRelease ready"},
	"WaitingForGit":                {"Progressing", "Waiting for Flux to apply consistent declarations"},
	"Progressing":                  {"Progressing", "Waiting for Flux to verify the selected bundle"},
	"BootstrapRequired":            {"Blocked", "Run chomage to reconcile the namespace, installer and platform permissions"},
	"AwaitingDelegation":           {"Blocked", "Run chomage to verify self-update delegation"},
	"GitSyncSuspended":             {"Blocked", "Inspect the suspended instance Kustomization"},
	"GitSyncFailed":                {"Failed", "Inspect the failed instance Kustomization"},
	"GitSyncStalled":               {"Failed", "Inspect the stalled instance Kustomization"},
	"ReconciliationSuspended":      {"Blocked", "Inspect suspended platform resources"},
	"ReconciliationStalled":        {"Failed", "Inspect the stalled platform rollout"},
	"ClusterNotReady":              {"Blocked", "Check that Flux applied exactly one active Cluster"},
	"InvalidCluster":               {"Blocked", "Check the Cluster delegation settings"},
	"OwnershipConflict":            {"Blocked", "Verify ownership of platform declarations and Flux resources"},
	"InvalidSource":                {"Blocked", "Check the platform digest and OCIRepository reference"},
	"SourceMissing":                {"Blocked", "Run chomage to restore the platform source"},
	"SourcePathChanged":            {"Blocked", "Run chomage to reconcile the platform package location"},
	"SourcePatchRejected":          {"Unknown", "Check platform source admission and concurrent edits"},
	"SourceWriteUnconfirmed":       {"Unknown", "Rechecking the platform source before retry"},
	"SourceReadFailed":             {"Unknown", "Cannot read the platform source. Retrying"},
	"RolloutReadFailed":            {"Unknown", "Cannot read the platform Kustomizations. Retrying"},
	"ClusterReadFailed":            {"Unknown", "Cannot read the Cluster. Retrying"},
	"GitReadFailed":                {"Unknown", "Cannot read the instance Kustomization. Retrying"},
	"ApplicationReadFailed":        {"Unknown", "Cannot read the Application. Retrying"},
	"Reconciled":                   {"Ready", "Flux verified the selected platform bundle"},
}

// Messages are reconstructed from known reasons and validated names.
func describe(reason, registry string) diagnosis {
	if d, ok := registryReasons[reason]; ok {
		if coreapi.Name(registry) {
			d.message = "Registry/" + registry + " · " + d.message
		}
		return d
	}
	return applicationReasons[reason]
}

func (d diagnosis) status() string {
	switch d.state {
	case "Ready":
		return "True"
	case "Failed", "Blocked":
		return "False"
	default:
		return "Unknown"
	}
}

func ConditionFor(reason, registry string) (status, code, message string) {
	d := describe(reason, registry)
	if d.state == "" {
		return "Unknown", "ObservationUnavailable", "Check the Application controller"
	}
	return d.status(), reason, d.message
}

// Chomage owns both observations. A changed declaration invalidates the
// previous diagnosis, including the explanation of any previous failure.
func currentCondition(live map[string]any) (reason, state string) {
	meta, _ := live["metadata"].(map[string]any)
	status, _ := live["status"].(map[string]any)
	if meta["generation"] == nil || status["observedGeneration"] != meta["generation"] || meta["deletionTimestamp"] != nil {
		return "", ""
	}
	conditions, _ := status["conditions"].([]any)
	for _, raw := range conditions {
		c, _ := raw.(map[string]any)
		if c["type"] != "Ready" {
			continue
		}
		if state != "" || c["observedGeneration"] != meta["generation"] {
			return "", ""
		}
		reason, _ = c["reason"].(string)
		state, _ = c["status"].(string)
	}
	return reason, state
}

func ApplicationStatus(live map[string]any) (state, reason, message string) {
	reason, status := currentCondition(live)
	d := describe(reason, Application(live).Package.Registry)
	if status == d.status() && reason != "RegistryApproved" && d.state != "" {
		health := Health(live)
		if status == "True" && health == Ready || status == "False" && health == Failed || status == "Unknown" && health == Unknown {
			return d.state, reason, d.message
		}
	}
	if status == "False" {
		return "Failed", "ReconciliationFailed", "Inspect the Application conditions"
	}
	return "Unknown", "ObservationUnavailable", "Check the Application controller and the applied Git revision"
}
