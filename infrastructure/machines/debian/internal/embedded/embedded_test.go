package embedded

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func unpack(t *testing.T, tail []byte, base int64) (image, metadata []byte) {
	t.Helper()
	pos := 0
	take := func(n int) []byte {
		t.Helper()
		if n < 0 || n > len(tail)-pos {
			t.Fatal("truncated newc record")
		}
		pos += n
		return tail[pos-n : pos]
	}
	align := func() {
		for (base+int64(pos))%4 != 0 {
			if take(1)[0] != 0 {
				t.Fatal("bad newc padding")
			}
		}
	}
	align()
	if (len(tail)-pos)%512 != 0 {
		t.Fatal("incomplete cpio block")
	}
	for _, entry := range []struct {
		name string
		mode int
	}{
		{"embedded-config.sqsh", 0o100400}, {"extensions.yaml", 0o100644}, {"TRAILER!!!", 0},
	} {
		if string(take(6)) != "070701" {
			t.Fatal("missing newc header")
		}
		var fields [13]int
		for i := range fields {
			num, err := strconv.ParseUint(string(take(8)), 16, 32)
			if err != nil {
				t.Fatal("invalid header field")
			}
			fields[i] = int(num)
		}
		if fields[1] != entry.mode || fields[2] != 0 || fields[3] != 0 || fields[4] != 1 || fields[12] != 0 ||
			string(take(fields[11])) != entry.name+"\x00" {
			t.Fatal("unexpected file identity or attributes")
		}
		align()
		body := take(fields[6])
		align()
		switch entry.name {
		case "embedded-config.sqsh":
			image = body
		case "extensions.yaml":
			metadata = body
		default:
			if len(body) != 0 {
				t.Fatal("unexpected trailer contents")
			}
		}
	}
	if len(tail)-pos >= 512 || len(bytes.Trim(tail[pos:], "\x00")) != 0 {
		t.Fatal("extra bytes after trailer")
	}
	return image, metadata
}

func checkImage(t *testing.T, tool string, image, config []byte) {
	t.Helper()
	// The extractor needs a seekable input. Only synthetic test data is used.
	path := filepath.Join(t.TempDir(), "test.sqsh")
	if err := os.WriteFile(path, image, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "-processors", "1", "-quiet", "-no-progress", "-pf", "-", path)
	cmd.Dir = "/"
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	defer clear(out)
	if err != nil {
		t.Fatal("in-memory extraction failed")
	}
	meta, data, ok := bytes.Cut(out, []byte("#\n# START OF DATA - DO NOT MODIFY\n#\n"))
	if !ok || !bytes.Equal(data, config) {
		t.Fatal("unexpected extracted configuration")
	}
	want := fmt.Appendf(nil, `/ D 0 755 0 0
usr D 0 755 0 0
usr/local D 0 755 0 0
usr/local/etc D 0 755 0 0
usr/local/etc/talos D 0 755 0 0
usr/local/etc/talos/config.yaml R 0 400 0 0 %d 0 0
usr/local/etc/talos/config.yaml x security.selinux=system_u:object_r:system_state_t:s0
`, len(config))
	if !bytes.Equal(meta, want) {
		t.Fatal("unexpected rootfs tree, permissions, ownership or SELinux label")
	}
}

func TestBuild(t *testing.T) {
	tool, _ := exec.LookPath("unsquashfs")
	t.Setenv("PATH", "")
	t.Setenv("SOURCE_DATE_EPOCH", "invalid")
	config := []byte("version: v1alpha1\nmachine:\n  type: worker\n")
	original := bytes.Clone(config)
	want := fmt.Appendf(nil, `layers:
  - image: embedded-config.sqsh
    metadata:
      name: embedded-config
      version: "%x"
      author: Imager
      description: Virtual extension which embeds the machine configuration.
      compatibility:
        talos:
          version: ">= 1.0.0"
`, sha256.Sum256(original))
	// Pinned amd64 and arm64 sizes, then the two remaining alignments.
	for _, size := range []int64{96710144, 86896653, 1026, 1027} {
		tail, err := Build(t.Context(), config, size)
		if err != nil || len(tail) > maxTail {
			t.Fatal("failed to create a bounded tail", err)
		}
		image, metadata := unpack(t, tail, size)
		if !bytes.Equal(metadata, want) {
			t.Fatal("unexpected layer metadata or machine config digest")
		}
		if tool != "" {
			checkImage(t, tool, image, original)
		}
		clear(tail)
		if !bytes.Equal(config, original) {
			t.Fatal("modified or aliased the supplied configuration")
		}
	}
	large := make([]byte, maxConfig)
	rand.Read(large)
	defer clear(large)
	tail, err := Build(t.Context(), large, 86896653)
	if err != nil || len(tail) > maxTail {
		t.Fatal("maximum input failed", err)
	}
	defer clear(tail)
	image, _ := unpack(t, tail, 86896653)
	if tool != "" {
		checkImage(t, tool, image, large)
	}
}

func TestRefuseInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		length int
		size   int64
	}{{0, 1}, {maxConfig + 1, 1}, {1, 0}, {1, -1}, {1, 512<<20 + 1}} {
		if tail, err := Build(t.Context(), make([]byte, tc.length), tc.size); tail != nil || err != errBuild {
			t.Fatal("invalid input accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if tail, err := Build(ctx, []byte("synthetic"), 1); tail != nil || err != context.Canceled {
		t.Fatal("ignored cancellation")
	}
}

// Reference from mksquashfs 4.6.1 with zero timestamps, root ownership,
// -comp zstd -b 1M -noI -noD -no-fragments -noX -noId -no-duplicates
// -no-exports -no-sparse -nopad and the Talos security.selinux label.
func TestSquashReference(t *testing.T) {
	const want = "ea098188012d27a2d6b3fe3d914e1a117133063ba786cda810474c6a7cc1a4b1"
	if fmt.Sprintf("%x", sha256.Sum256(squash([]byte("example\n")))) != want {
		t.Fatal("image differs from mksquashfs")
	}
}
