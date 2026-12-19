package intent

import "errors"

const (
	PlatformName      = "chomage"
	PlatformSource    = "chomage-platform"
	OperatorName      = "chomage-operator"
	OperatorPackage   = "operator"
	OperatorNamespace = "chomage-system"
	CRDNamespace      = "chomage-crds"
)

// Only init uses these defaults. Any compatible pinned release can be selected in Git.
const (
	PlatformVersion = "1.4.0"
	PlatformDigest  = "sha256:3123b628d1f74f01a8a5306c4846697a80f6c099d8cf80ddc0aae7dca5ec989c"
)

func DefaultPlatform() Application {
	return Application{Package: PlatformName, Version: PlatformVersion, Digest: PlatformDigest}
}

func BootstrapApplication(name, pkg string) bool {
	return name == PlatformName || name == OperatorName || name == CRDNamespace ||
		pkg == PlatformName || pkg == OperatorPackage || pkg == CRDNamespace
}

func (a Application) ValidPlatform() bool {
	return a.Package == PlatformName && ValidApplication(PlatformName, a.Package, a.Version) &&
		Digest(a.Digest) && len(a.Values) == 0 && a.Repository == nil
}

func (c Config) PlatformRef() string {
	a := c.Applications[PlatformName]
	if !a.ValidPlatform() || !c.PullRegistry().Valid() {
		return ""
	}
	return c.PullRegistry().Repository + "/releases/chomage@" + a.Digest
}

func (c Config) DeliveryPrerequisites() error {
	if c.PlatformRef() == "" {
		return errors.New("bootstrap requires a Registry and Application chomage with package chomage, an exact version, a release digest and no values")
	}
	return nil
}
