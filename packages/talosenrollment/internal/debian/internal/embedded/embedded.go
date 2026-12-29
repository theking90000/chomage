// Package embedded builds the embedded-config layer consumed by Talos
// v1.15.0 init. It accepts a caller-verified machine configuration and
// never opens an artifact, contacts a guest or starts a boot.
package embedded

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
)

const (
	maxConfig  = 1 << 20
	maxTail    = 2 << 20
	configPath = "usr/local/etc/talos/config.yaml"
	stateLabel = "system_u:object_r:system_state_t:s0"
	// Match pkg/imager/embed.go and pkg/machinery/extensions.Config.
	layers = `layers:
  - image: embedded-config.sqsh
    metadata:
      name: embedded-config
      version: "%x"
      author: Imager
      extraInfo: "%s"
      description: Virtual extension which embeds the machine configuration.
      compatibility:
        talos:
          version: ">= 1.0.0"
`
)

var errBuild = errors.New("could not build the in-memory Talos embedded configuration")

// Build returns a newc archive to append directly to an unmodified, verified
// stock initramfs. The caller owns and must clear both sensitive slices.
func Build(ctx context.Context, machineConfig, evidence []byte, initramfsSize int64) ([]byte, error) {
	if len(evidence) > 64<<10 || len(machineConfig) == 0 || len(machineConfig) > maxConfig || initramfsSize <= 0 || initramfsSize > 512<<20 {
		return nil, errBuild
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	image := squash(machineConfig)
	defer clear(image)
	if len(image) > maxTail-4096 {
		return nil, errBuild
	}
	metadata := fmt.Appendf(nil, layers, sha256.Sum256(machineConfig), base64.StdEncoding.EncodeToString(evidence))
	defer clear(metadata)
	tail := archive(image, metadata, initramfsSize)
	if err := ctx.Err(); err != nil {
		clear(tail)
		return nil, err
	}
	return tail, nil
}

func archive(image, metadata []byte, initramfsSize int64) []byte {
	// Linux requires raw newc headers on four-byte boundaries relative to
	// the entire initramfs, including preceding compressed members.
	prefix := int(-initramfsSize & 3)
	out := make([]byte, prefix, len(image)+4096)
	var zeros [512]byte
	align := func(n int) {
		padding := -(len(out) - prefix) & (n - 1)
		out = append(out, zeros[:padding]...)
	}
	entry := func(ino, mode int, name string, data []byte) {
		out = append(out, "070701"...)
		for _, field := range []int{ino, mode, 0, 0, 1, 0, len(data), 0, 0, 0, 0, len(name) + 1, 0} {
			out = fmt.Appendf(out, "%08x", field)
		}
		out = append(out, name...)
		out = append(out, 0)
		align(4)
		out = append(out, data...)
		align(4)
	}
	entry(1, 0o100400, "embedded-config.sqsh", image)
	entry(2, 0o100644, "extensions.yaml", metadata)
	entry(0, 0, "TRAILER!!!", nil)
	align(512)
	return out
}
