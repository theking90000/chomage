// Package artifacts selects and verifies immutable Talos release assets.
// It never resolves mutable tags at runtime, extracts files or executes them.
// The catalogue pins content integrity. Publisher signature verification is
// a separate concern. See README.md for the sources and verification scope.
package artifacts

import (
	"errors"

	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
)

const Version = versions.Talos
const releaseURL = "https://github.com/siderolabs/talos/releases/download/" + Version + "/"
const installer = "factory.talos.dev/metal-installer/376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba@sha256:"
const index = installer + "7d226f055d7d7ef57d3334960fa770a0e88f385442c3c3bae2bca86b258c4b5d"

var (
	ErrUnsupported = errors.New("no pinned Talos release for this version and architecture")
	ErrUnpinned    = errors.New("asset does not match the Talos release catalogue")
	ErrIntegrity   = errors.New("Talos artifact size or SHA-256 mismatch")
	ErrCache       = errors.New("unsafe or unavailable Talos artifact cache")
	ErrDownload    = errors.New("Talos release download failed")
)

// Asset describes a bare-metal boot artifact. SHA256 is lowercase hex.
type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Release struct {
	Version        string `json:"version"`
	Arch           string `json:"arch"`
	Kernel         Asset  `json:"kernel"`
	Initramfs      Asset  `json:"initramfs"`
	Installer      string `json:"installer"`      // Platform-specific OCI reference.
	InstallerIndex string `json:"installerIndex"` // Multi-platform OCI reference.
}

func asset(name string, size int64, hash string) Asset {
	return Asset{Name: name, URL: releaseURL + name, Size: size, SHA256: hash}
}

// Select returns a copy. Every cache operation checks all asset fields again.
func Select(version, arch string) (Release, error) {
	if version != Version {
		return Release{}, ErrUnsupported
	}
	r := Release{Version: Version, Arch: arch, InstallerIndex: index}
	switch arch {
	case "amd64":
		r.Kernel = asset("vmlinuz-amd64", 19374592, "c5538f6efa67fd3315710557942823bcb46e10b50da2394fa73711643071f3d3")
		r.Initramfs = asset("initramfs-amd64.xz", 96710144, "fb0bc89cf7010243f0a361c6037aa0be5c8a877272540e0164aefdb7098eaa83")
		r.Installer = installer + "5509544dd47cae11637fc0f24d4373dddd1c35b586cee8c66edb52ba50ad2788"
	case "arm64":
		r.Kernel = asset("vmlinuz-arm64", 19227136, "a42a77e80ad8449e0339d2d8284b8b04f0354abb453c3f589e427ca52e668bea")
		r.Initramfs = asset("initramfs-arm64.xz", 86896653, "cda7beef3a175f3ea35565475a1bc635f7140bf18c20a08acce39e6b0e153d47")
		r.Installer = installer + "1ce8874025e57d7fd2ed4f26e8ad4c0acdbf2f9edcf06103c6b12f357e321a1a"
	default:
		return Release{}, ErrUnsupported
	}
	return r, nil
}

func (a Asset) pinned() bool {
	for _, arch := range []string{"amd64", "arm64"} {
		r, err := Select(Version, arch)
		if err == nil && (r.Kernel == a || r.Initramfs == a) {
			return true
		}
	}
	return false
}
