package debian

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian/internal/embedded"
)

//go:embed ramboot.py
var ramBoot string

//go:embed grubboot.py
var grubBoot string

const Version = "v1.15.0"

type asset struct {
	name   string
	size   int64
	digest string
}

// Sizes and SHA-256 digests from the immutable Talos v1.15.0 release.
var images = map[string][2]asset{
	"amd64": {
		{"vmlinuz-amd64", 20165120, "6d9e24eea19f13fdb3f37d3422962acb1c8087f013fa46f012424e4736aadc78"},
		{"initramfs-amd64.xz", 94479261, "ea1f12a52f1cf4e4fe006fb5da128a5cbf8bfe30346ba90000d3913092ba5cf0"},
	},
	"arm64": {
		{"vmlinuz-arm64", 20271616, "00f5c330620b9d07e2b8d4c5bd173290ad23a60affc8bcdfead89c3e14f7019c"},
		{"initramfs-arm64.xz", 84802897, "68ac5c6f753b815ccfd21985649731893c9067ce1269896cfd394ec91451eeac"},
	},
}

func (a asset) load(ctx context.Context) ([]byte, error) {
	tr := &http.Transport{DisableCompression: true}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, CheckRedirect: func(r *http.Request, prior []*http.Request) error {
		if len(prior) != 1 || r.URL.Scheme != "https" || r.URL.Host != "release-assets.githubusercontent.com" ||
			r.URL.User != nil || !strings.HasPrefix(r.URL.Path, "/github-production-release-asset/109451092/") {
			return ErrStaging
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://github.com/siderolabs/talos/releases/download/"+Version+"/"+a.name, nil)
	if err != nil {
		return nil, ErrStaging
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrStaging
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrStaging
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, a.size+1))
	if err != nil || int64(len(b)) != a.size || fmt.Sprintf("%x", sha256.Sum256(b)) != a.digest {
		return nil, ErrStaging
	}
	return b, nil
}

func (f Facts) UsesGRUB() bool { return len(f.grub) == 64 }

func (f Facts) Eligible() error {
	switch {
	case f.Identity.UUID == "":
		return fmt.Errorf("%w, missing hardware UUID", ErrIdentity)
	case f.HandoffGuard != "clear" || !f.BootIdle || f.grub == "pending" || f.KexecLoaded:
		return fmt.Errorf("%w, existing handoff or system transition, inspect the guest console", ErrPrerequisite)
	case f.Lockdown != "none" || f.Firmware == "bios" && f.SecureBoot != "not-applicable" ||
		f.Firmware == "uefi" && f.SecureBoot != "disabled" && f.SecureBoot != "absent":
		return fmt.Errorf("%w, kernel lockdown or Secure Boot active or unknown", ErrPrerequisite)
	case f.SwapTotalBytes != 0:
		return fmt.Errorf("%w, swap is enabled", ErrPrerequisite)
	case !f.Link.bootRoute() || f.Link.MTU < 1500:
		return fmt.Errorf("%w, expected one default route and uplink MTU of at least 1500", ErrPrerequisite)
	case !f.UsesGRUB() && (!f.KexecConfigured || !f.KexecFileConfigured || f.KexecDisabled):
		return fmt.Errorf("%w, no usable GRUB one-shot or kexec file loading", ErrPrerequisite)
	}
	return f.checkLayout()
}

// Fetch the pinned release before the final authorization check. Downloading
// both images can take longer than the inspection and transfer combined.
type Images struct {
	arch            string
	kernel, archive []byte
}

func (f Facts) Download(ctx context.Context) (*Images, error) {
	assets, ok := images[f.Arch]
	if !ok {
		return nil, ErrUnsupported
	}
	kernel, err := assets[0].load(ctx)
	if err != nil {
		return nil, err
	}
	archive, err := assets[1].load(ctx)
	if err != nil {
		return nil, err
	}
	return &Images{f.Arch, kernel, archive}, nil
}

// A staged image is inert. The guest waits on this same SSH session for
// the guarded handoff. Closing the connection before dispatch aborts it.
type Transfer struct {
	guest         *Guest
	session       *ssh.Session
	input         io.WriteCloser
	output        *bufio.Reader
	digest, guard string
	before        Facts
	required      int64
}

func (g *Guest) Stage(ctx context.Context, f Facts, downloaded *Images, config, evidence []byte) (*Transfer, error) {
	if err := f.Eligible(); err != nil {
		return nil, err
	}
	assets, ok := images[f.Arch]
	if !ok || downloaded == nil || downloaded.arch != f.Arch {
		return nil, ErrUnsupported
	}
	k, init := assets[0], assets[1]
	tail, err := embedded.Build(ctx, config, evidence, init.size)
	if err != nil {
		return nil, err
	}
	defer clear(tail)
	total := k.size + init.size + int64(len(tail))
	if total >= 128<<20 || f.AvailableBytes < (512<<20)+3*total {
		return nil, ErrPrerequisite
	}
	serial := "ttyS0"
	if f.Arch == "arm64" {
		serial = "ttyAMA0"
	}
	args := "talos.platform=metal console=" + serial + " console=tty0 talos.halt_if_installed=1 init_on_alloc=1 slab_nomerge pti=on consoleblank=0 nvme_core.io_timeout=4294967295 printk.devkmsg=on selinux=1 module.sig_enforce=1 proc_mem.force_override=never"
	grub := ""
	if f.UsesGRUB() {
		// An early config would replace the restricted maintenance network.
		grub = " " + f.grub
	} else {
		args += " talos.config.early=" + fallbackFirewall()
	}
	tailHash := fmt.Sprintf("%x", sha256.Sum256(tail))
	manifest := fmt.Sprintf("%s %s %s %s %s %s %s %s %d %s %s%s\n%d %s\n%d %s\n%d %s\n%s\n",
		f.BootID, f.SSHPeerIPv4, f.GuestAddress, f.GuestPort, f.Arch, Version, f.Link.Name, f.Link.MAC, f.Link.PrefixLength, f.Link.Gateway,
		f.SecureBoot, grub, k.size, k.digest, init.size, init.digest, len(tail), tailHash, args)
	latest, err := g.Inspect()
	if err != nil || latest.AvailableBytes < (512<<20)+3*total {
		return nil, ErrPrerequisite
	}
	latest.AvailableBytes = f.AvailableBytes
	if !reflect.DeepEqual(latest, f) {
		return nil, ErrIdentity
	}
	if g.conn.SetDeadline(time.Now().Add(5*time.Minute)) != nil {
		return nil, ErrStaging
	}
	session, err := g.client.NewSession()
	if err != nil {
		return nil, ErrStaging
	}
	in, err := session.StdinPipe()
	if err != nil {
		return nil, ErrStaging
	}
	out, err := session.StdoutPipe()
	if err != nil {
		return nil, ErrStaging
	}
	session.Stderr = &bounded{conn: g.conn}
	program := bootProbes + "\n" + grubBoot + "\n" + ramBoot
	command := `/usr/bin/python3 -I -B -S -c '` + strings.ReplaceAll(program, "'", `'\''`) + "'"
	if session.Start(g.command(command)) != nil {
		return nil, ErrStaging
	}
	if _, err := io.WriteString(in, manifest); err != nil {
		return nil, ErrStaging
	}
	reader := bufio.NewReaderSize(out, 512)
	line, err := reader.ReadSlice('\n')
	guard, ok := strings.CutPrefix(strings.TrimSuffix(string(line), "\n"), "ready ")
	if err != nil || !ok || !validGuard(guard) {
		return nil, ErrStaging
	}
	for _, data := range [][]byte{downloaded.kernel, downloaded.archive, tail} {
		if n, err := in.Write(data); err != nil || n != len(data) {
			return nil, ErrStaging
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(manifest)))
	line, err = reader.ReadSlice('\n')
	if err != nil || string(line) != "verified "+k.digest+" "+init.digest+" "+tailHash+" "+digest+"\n" {
		return nil, ErrStaging
	}
	return &Transfer{guest: g, session: session, input: in, output: reader, digest: digest, guard: guard, before: f, required: (512 << 20) + 2*total}, nil
}

// Recheck identity on the second channel while holding the guest guard.
func (t *Transfer) Recheck() error {
	now, err := t.guest.Inspect()
	if err != nil || now.HandoffGuard != t.guard || now.AvailableBytes < t.required {
		return ErrIdentity
	}
	now.HandoffGuard = t.before.HandoffGuard
	now.AvailableBytes = t.before.AvailableBytes
	if !reflect.DeepEqual(now, t.before) {
		return ErrIdentity
	}
	return t.guest.conn.SetDeadline(time.Now().Add(25 * time.Second))
}

// Dispatch once. An interrupted or missing acknowledgement is inconclusive.
func (t *Transfer) Dispatch() bool {
	in := t.input
	t.input = nil
	if in == nil {
		return false
	}
	if _, err := io.WriteString(in, "handoff "+t.digest+"\n"); err != nil || in.Close() != nil {
		return false
	}
	line, err := t.output.ReadSlice('\n')
	if err != nil || string(line) != "queued\n" {
		return false
	}
	_, err = t.output.ReadByte()
	return err == io.EOF && t.session.Wait() == nil
}

// If the embedded full configuration is missing, keep ingress closed.
func fallbackFirewall() string {
	const rule = "apiVersion: v1alpha1\nkind: NetworkDefaultActionConfig\ningress: block\n"
	// One RFC 8878 single-segment frame containing a final raw block.
	n := len(rule)
	frame := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x20, byte(n), byte(n<<3 | 1), byte(n >> 5), 0}
	return base64.StdEncoding.EncodeToString(append(frame, rule...))
}
