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
	EditorNamespace   = "chomage-editor"
	CRDNamespace      = "chomage-crds"
)

func BootstrapApplication(name string) bool {
	return name == PlatformName || name == OperatorName || name == CRDNamespace || name == EditorNamespace
}

func (a Application) ValidPlatform() bool {
	return ValidApplication(PlatformName, a.Package, a.Version) &&
		Digest(a.Digest) && len(a.Values) == 0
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
		if !c.PullRegistry().Valid() {
			return errors.New("installation requires Application/chomage. Select a Registry with Cluster.spec.registry and run chomage create registry to choose a release")
		}
		return fmt.Errorf("installation requires Application/chomage. Run chomage create registry and select %s with a pull credential, or declare the release version and digest in Git", c.Registry)
	}
	if c.PlatformRef() == "" {
		return errors.New("bootstrap requires Application chomage with a declared package registry, an exact version, a release digest and no values")
	}
	return nil
}
