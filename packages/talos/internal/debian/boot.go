package debian

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/theking90000/chomage/packages/talos/internal/debian/internal/embedded"
)

//go:embed ramboot.py
var ramBoot string

//go:embed grubboot.py
var grubBoot string

const Version = "v1.14.8"

type asset struct {
	name   string
	size   int64
	digest string
}

// Fixed release pins from infrastructure/bootstrap/artifacts on main.
var images = map[string][2]asset{
	"amd64": {
		{"vmlinuz-amd64", 19374592, "c5538f6efa67fd3315710557942823bcb46e10b50da2394fa73711643071f3d3"},
		{"initramfs-amd64.xz", 96710144, "fb0bc89cf7010243f0a361c6037aa0be5c8a877272540e0164aefdb7098eaa83"},
	},
	"arm64": {
		{"vmlinuz-arm64", 19227136, "a42a77e80ad8449e0339d2d8284b8b04f0354abb453c3f589e427ca52e668bea"},
		{"initramfs-arm64.xz", 86896653, "cda7beef3a175f3ea35565475a1bc635f7140bf18c20a08acce39e6b0e153d47"},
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

func (f Facts) Eligible() error {
	if f.Identity.UUID == "" || f.HandoffGuard != "clear" || !f.BootIdle || f.grub == "pending" ||
		f.Lockdown != "none" || f.KexecLoaded || f.SwapTotalBytes != 0 || !f.Link.bootRoute() || f.Link.MTU < 1500 ||
		f.Firmware == "bios" && f.SecureBoot != "not-applicable" ||
		f.Firmware == "uefi" && f.SecureBoot != "disabled" && f.SecureBoot != "absent" ||
		f.grub == "none" && (!f.KexecConfigured || !f.KexecFileConfigured || f.KexecDisabled) {
		return ErrPrerequisite
	}
	return f.checkLayout()
}

// A staged image is inert. The guest waits on this same SSH session for
// the guarded handoff. Closing the connection before dispatch aborts it.
type Transfer struct {
	guest         *Guest
	input         io.WriteCloser
	output        *bufio.Reader
	digest, guard string
	before        Facts
}

func (g *Guest) Stage(ctx context.Context, f Facts, config []byte) (*Transfer, error) {
	if err := f.Eligible(); err != nil {
		return nil, err
	}
	assets, ok := images[f.Arch]
	if !ok {
		return nil, ErrUnsupported
	}
	k, init := assets[0], assets[1]
	tail, err := embedded.Build(ctx, config, init.size)
	if err != nil {
		return nil, err
	}
	defer clear(tail)
	total := k.size + init.size + int64(len(tail))
	if total >= 128<<20 || f.AvailableBytes < (512<<20)+3*total {
		return nil, ErrPrerequisite
	}
	// No SSH I/O during the download. Keep the enclosing pass deadline
	// instead of allowing the previous inspection deadline to close SSH.
	deadline, ok := ctx.Deadline()
	if !ok || g.conn.SetDeadline(deadline) != nil {
		return nil, ErrStaging
	}
	kernel, err := k.load(ctx)
	if err != nil {
		return nil, err
	}
	archive, err := init.load(ctx)
	if err != nil {
		return nil, err
	}

	// An early config would replace the restricted maintenance network.
	serial := "ttyS0"
	if f.Arch == "arm64" {
		serial = "ttyAMA0"
	}
	args := "talos.platform=metal console=" + serial + " console=tty0 talos.halt_if_installed=1 init_on_alloc=1 slab_nomerge pti=on consoleblank=0 nvme_core.io_timeout=4294967295 printk.devkmsg=on selinux=1 module.sig_enforce=1 proc_mem.force_override=never"
	grub := ""
	if f.grub != "none" {
		grub = " " + f.grub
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
	for _, data := range [][]byte{kernel, archive, tail} {
		if n, err := in.Write(data); err != nil || n != len(data) {
			return nil, ErrStaging
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(manifest)))
	line, err = reader.ReadSlice('\n')
	if err != nil || string(line) != "verified "+k.digest+" "+init.digest+" "+tailHash+" "+digest+"\n" {
		return nil, ErrStaging
	}
	return &Transfer{g, in, reader, digest, guard, f}, nil
}

// Recheck identity on the second channel while holding the guest guard.
func (t *Transfer) Recheck() error {
	now, err := t.guest.Inspect()
	if err != nil || now.HandoffGuard != t.guard {
		return ErrIdentity
	}
	now.HandoffGuard = t.before.HandoffGuard
	now.AvailableBytes = t.before.AvailableBytes // The guest enforces the post-transfer bound.
	if !reflect.DeepEqual(now, t.before) {
		return ErrIdentity
	}
	return nil
}

// Dispatch once. An interrupted or missing acknowledgement is inconclusive.
func (t *Transfer) Dispatch() bool {
	if _, err := io.WriteString(t.input, "handoff "+t.digest+"\n"); err != nil || t.input.Close() != nil {
		return false
	}
	line, err := t.output.ReadSlice('\n')
	return err == nil && string(line) == "queued\n"
}
