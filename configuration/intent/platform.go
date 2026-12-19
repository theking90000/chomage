package intent

import (
	"errors"
	"fmt"
)

const (
	PlatformName      = "chomage"
	PlatformSource    = "chomage-platform"
	OperatorName      = "chomage-operator"
	OperatorPackage   = "operator"
	OperatorNamespace = "chomage-system"
	CRDNamespace      = "chomage-crds"
)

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
	if _, present := c.Applications[PlatformName]; !present {
		if !c.PullRegistry().Valid() {
			return errors.New("installation requires Application/chomage. Select a Registry with Cluster.spec.registry and run chomage create registry to choose a release")
		}
		return fmt.Errorf("installation requires Application/chomage. Run chomage create registry and select %s with a pull credential, or declare the release version and digest in Git", c.Registry)
	}
	if c.PlatformRef() == "" {
		return errors.New("bootstrap requires a Registry and Application chomage with package chomage, an exact version, a release digest and no values")
	}
	return nil
}
