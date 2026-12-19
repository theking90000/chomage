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

	// Bootstrap records the approved defaults on the operator HelmRelease.
	// The running image cannot contain its own registry digest.
	PlatformVersionAnnotation = "chomage.dev/platform-version"
	OperatorImageAnnotation   = "chomage.dev/default-operator-image"
)

// A product version selects one immutable set of compatible artifacts.
// Chart versions are independent of the product and of each other.
const (
	PlatformVersion      = "1.2.0"
	CRDChartVersion      = "1.0.0"
	CRDChartDigest       = "sha256:a059af4259653b6f36a47fe7dcde3afde5ae6b704ddfadd82591965de468a82a"
	OperatorChartVersion = "1.1.0"
	OperatorChartDigest  = "sha256:e21592f4dcdd14e74e2d329362a27bc9249e787ced0927c60abfe937ca57485d"
	OperatorImageDigest  = "sha256:b1fdb0d19db8ee4de9493b5e3c4bfec3c058d7034009d60cf47216e422e1079f"
)

func DefaultPlatform() Application {
	return Application{Package: PlatformName, Version: PlatformVersion}
}

// Neither a reserved name nor a platform package may create a workload release.
func BootstrapApplication(name, pkg string) bool {
	return name == PlatformName || name == OperatorName || name == CRDNamespace ||
		pkg == PlatformName || pkg == OperatorPackage || pkg == CRDNamespace
}

// OperatorDigest resolves the only allowed override. Bootstrap supplies the
// release pin directly and the controller reads it from the protected release.
func (a Application) OperatorDigest(fallback string) string {
	if a.Repository != nil || a.Package != PlatformName || !ValidApplication(PlatformName, a.Package, a.Version) || !Digest(fallback) {
		return ""
	}
	if len(a.Values) == 0 {
		return fallback
	}
	image, _ := a.Values["image"].(map[string]any)
	digest, _ := image["digest"].(string)
	if len(a.Values) != 1 || len(image) != 1 || !Digest(digest) {
		return ""
	}
	return digest
}

func (c Config) OperatorImageRef() string {
	app := c.Applications[PlatformName]
	if app.Version != PlatformVersion || c.PullRegistry().Repository == "" {
		return ""
	}
	digest := app.OperatorDigest(OperatorImageDigest)
	if digest == "" {
		return ""
	}
	ref, _ := pinnedImage(c.PullRegistry().Repository+"/images/operator", digest)
	return ref
}

// DeliveryPrerequisites runs before machine installation or changes to Flux.
func (c Config) DeliveryPrerequisites() error {
	app, ok := c.Applications[PlatformName]
	if !ok || c.PullRegistry().Repository == "" {
		return errors.New("bootstrap requires a Registry and Application chomage")
	}
	if app.Version != PlatformVersion {
		return fmt.Errorf("this CLI supports Chomage %s, the Application declares %s", PlatformVersion, app.Version)
	}
	if c.OperatorImageRef() == "" {
		return errors.New("Application chomage requires package chomage and a Registry, with only an optional values.image.digest")
	}
	return nil
}

// ValidPlatform checks the release selector shared by bootstrap and the controller.
// Only the signed artifact supplies component versions and values.
func (a Application) ValidPlatform() bool {
	return a.Package == PlatformName && ValidApplication(PlatformName, a.Package, a.Version) &&
		Digest(a.Digest) && len(a.Values) == 0 && a.Repository == nil
}
