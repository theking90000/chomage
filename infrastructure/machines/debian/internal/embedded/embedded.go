// Package embedded builds the embedded-config layer consumed by Talos
// v1.14.8 init. It accepts a caller-verified machine configuration and
// never opens an artifact, contacts a guest or starts a boot.
package embedded

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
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
      description: Virtual extension which embeds the machine configuration.
      compatibility:
        talos:
          version: ">= 1.0.0"
`
)

var errBuild = errors.New("could not build the in-memory Talos embedded configuration")

// Build returns a newc archive to append directly to an unmodified, verified
// stock initramfs. The caller owns and must clear both sensitive slices.
func Build(ctx context.Context, machineConfig []byte, initramfsSize int64) ([]byte, error) {
	if len(machineConfig) == 0 || len(machineConfig) > maxConfig || initramfsSize <= 0 || initramfsSize > 512<<20 {
		return nil, errBuild
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	image, err := squash(ctx, machineConfig)
	defer clear(image)
	if stopped := ctx.Err(); stopped != nil {
		return nil, stopped
	}
	if err != nil {
		return nil, errBuild
	}
	metadata := fmt.Appendf(nil, layers, sha256.Sum256(machineConfig))
	defer clear(metadata)
	tail := archive(image, metadata, initramfsSize)
	if err := ctx.Err(); err != nil {
		clear(tail)
		return nil, err
	}
	return tail, nil
}

func squash(ctx context.Context, config []byte) ([]byte, error) {
	fd, err := unix.MemfdCreate("talos-layer", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, errBuild
	}
	f := os.NewFile(uintptr(fd), "talos-layer")
	defer f.Close()
	defer f.Truncate(0)
	cmd := exec.CommandContext(ctx, "/usr/bin/mksquashfs", "-", "/proc/self/fd/3",
		"-tar", "-noappend", "-no-recovery", "-exit-on-error", "-quiet", "-no-progress",
		"-all-root", "-root-mode", "0755", "-mkfs-time", "0", "-all-time", "0", "-xattrs",
		"-processors", "1", "-mem", "16M", "-comp", "zstd", "-Xcompression-level", "18")
	cmd.Dir = "/"
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	cmd.ExtraFiles = []*os.File{f}
	// Keep both diagnostic streams on /dev/null. Send the tar directly to
	// stdin so a plaintext archive never needs a file or a second buffer.
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errBuild
	}
	if cmd.Start() != nil {
		in.Close()
		return nil, errBuild
	}
	writeErr := writeTar(in, config)
	closeErr := in.Close()
	if cmd.Wait() != nil || writeErr != nil || closeErr != nil {
		return nil, errBuild
	}
	st, err := f.Stat()
	// Reserve 4 KiB for both file headers, metadata, trailer and padding.
	if err != nil || st.Size() < 96 || st.Size() > maxTail-4096 {
		return nil, errBuild
	}
	image := make([]byte, st.Size())
	// SquashFS v4 superblock: Zstandard (6), and an xattr table for the
	// SELinux label. Tools that silently drop the PAX record must fail.
	le := binary.LittleEndian
	if _, err := f.ReadAt(image, 0); err != nil || string(image[:4]) != "hsqs" ||
		le.Uint16(image[20:]) != 6 || le.Uint16(image[28:]) != 4 ||
		le.Uint64(image[56:]) < 96 || le.Uint64(image[56:]) >= uint64(len(image)) {
		clear(image)
		return nil, errBuild
	}
	return image, nil
}

// Only the upstream extension's rootfs enters SquashFS. Its manifest is
// represented by the single layer metadata record in extensions.yaml.
func writeTar(dst io.Writer, config []byte) error {
	w := tar.NewWriter(dst)
	for _, path := range []string{"usr", "usr/local", "usr/local/etc", "usr/local/etc/talos"} {
		if err := w.WriteHeader(&tar.Header{Name: path, Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
			return err
		}
	}
	if err := w.WriteHeader(&tar.Header{
		Name: configPath, Mode: 0o400, Typeflag: tar.TypeReg, Size: int64(len(config)),
		PAXRecords: map[string]string{"SCHILY.xattr.security.selinux": stateLabel},
	}); err != nil {
		return err
	}
	if _, err := w.Write(config); err != nil {
		return err
	}
	return w.Close()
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
