package intent

import "errors"

const (
	DefaultSync         = "chomage-sync"
	WorkloadOwner       = "access"
	DefinitionInstaller = "chomage-definition-sync"
	DefaultWorkloads    = "chomage-apps"
	PlatformName        = "chomage"
	PlatformSource      = "chomage-platform"
	OperatorName        = "chomage-operator"
	OperatorPackage     = "operator"
	OperatorNamespace   = "chomage-system"
	EditorNamespace     = "chomage-editor"
	UpdaterNamespace    = "chomage-updater"
	PlatformNamespace   = DefaultSync
	CRDSource           = "chomage-crds"
)

func (a Application) ValidPlatform() bool {
	return ValidApplication(PlatformName, a.Package, a.Version) &&
		Digest(a.Digest) && len(a.Values) == 0 && a.Namespace == ""
}

func (c Config) PlatformRef() string {
	a := c.Applications[PlatformName]
	path, ok := c.PackagePath(a.Package)
	if !a.ValidPlatform() || !ok {
		return ""
	}
	return path + "@" + a.Digest
}

func (c Config) DeliveryPrerequisites() error {
	if _, present := c.Applications[PlatformName]; !present {
		return errors.New("installation requires Application/chomage. Run chomage create registry with a pull credential to choose a release, or declare the release version and digest in Git")
	}
	if c.PlatformRef() == "" {
		return errors.New("bootstrap requires Application chomage with a declared package registry, an exact version, a release digest and no values or namespace")
	}
	return nil
}
