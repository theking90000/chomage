package talosenrollment

import (
	"bufio"
	"context"
	"fmt"
	"os"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

// The controlling terminal is independent of the declaration source and stdin.
// Never retain a reply or treat a previous inspection as approval to erase.
func approve(ctx context.Context, description, phrase string) error {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return blocked("interactive approval required on a controlling terminal")
	}
	defer f.Close()
	if !term.IsTerminal(int(f.Fd())) {
		return blocked("interactive terminal unavailable")
	}
	if _, err = fmt.Fprintf(f, "\n%s\nType %q to proceed or press Enter to decline.\n> ", description, phrase); err != nil {
		return blocked("cannot display approval request")
	}
	p := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		n, err := unix.Poll(p, 250)
		if err == unix.EINTR || err == nil && n == 0 {
			continue
		}
		if err != nil || p[0].Revents != unix.POLLIN {
			return blocked("approval terminal unavailable")
		}
		line, err := bufio.NewReaderSize(f, 1024).ReadSlice('\n')
		if err != nil || string(line) != phrase+"\n" {
			return blocked("operator declined approval")
		}
		break
	}
	return ctx.Err()
}

func (t *target) approveBoot(ctx context.Context, f debian.Facts, maintenanceID string) error {
	pin, _, _, _, err := ssh.ParseAuthorizedKey([]byte(f.SSHHostKey))
	if err != nil {
		return blocked("invalid SSH host key")
	}
	what := fmt.Sprintf("Machine/%s at %q port %d, SSH %s\nHardware UUID %s, uplink %s, Debian boot %s\nRoot disk %s (%d bytes), Talos %s %s, TalosConfiguration/%s, NetworkMember/%s",
		t.Machine, t.provisioning.SSH.Address, f.SSHPort, ssh.FingerprintSHA256(pin), f.Identity.UUID, f.Identity.MAC, f.BootID,
		f.Identity.Disk, f.Identity.Bytes, debian.Version, f.Arch, t.Configuration, t.Network.Member)
	if t.provisioning.SSH.HostKey == "" {
		what += "\nFirst use. Verify the SSH fingerprint independently before approving."
	}
	if f.UsesGRUB() && maintenanceID == "" {
		return approve(ctx, what+"\nStage a one-shot GRUB entry and reboot into temporary Talos maintenance.",
			"BOOT "+t.Machine+" "+f.BootID)
	}
	boot := f.BootID
	if maintenanceID != "" {
		what += "\nVerified maintenance boot " + maintenanceID
		boot = maintenanceID
	} else {
		what += "\nStart the installer through kexec."
	}
	return approve(ctx, what+"\nInstalling Talos will permanently erase this disk.",
		"ERASE "+t.Machine+" "+f.Identity.Disk+" "+boot)
}
