package installation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"

	"golang.org/x/sys/unix"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/networking/operator"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type installer struct {
	current                     intent.Config
	keys                        *profile.Session
	git                         *journal
	ui                          terminal
	ops                         operations
	connect                     func(context.Context, intent.Config, operator.KeySource) (context.Context, func(), error)
	debianBoot, maintenanceBoot string
}

// Next describes the only allowed continuation for this declaration. This function is offline and
// cannot establish whether an earlier external operation succeeded.
func Next(c intent.Config) (string, error) {
	if c.GitOps == nil || !c.GitOps.SingleBranch() || len(c.Retired) > 0 || !c.NeedsInstallation() ||
		c.Cluster.Talos != talosconfig.Version || c.Cluster.Kubernetes != "v1.37.1" || c.Cluster.Flux != "v2.10.2" {
		return "", errors.New("installation requires a new control plane or a queued worker, the supported platform versions and a private Git repository")
	}
	if len(c.Applications) > 0 && c.Charts == "" {
		return "", errors.New("set the trusted chart repository for the configured applications before installing")
	}
	if _, err := intent.Split(c); err != nil {
		return "", err
	}
	if c.Cluster.Trust.SystemUID != "" {
		return workerPlan(c)
	}
	if len(c.Enrolled().Machines) > 1 {
		return "", errors.New("declare one new control plane first, additional workers need a Tunnel and must omit enrollment pins")
	}
	if c.Cluster.Trust == (intent.Trust{}) {
		if len(c.Machines) == 0 {
			return "Enroll a fresh Debian 13 guest using the machine public key and its verified host fingerprint", nil
		}
		m := c.Machines[c.InstallTarget()]
		if m.Role != "controlplane" {
			return "", errors.New("the first Machine must be a controlplane")
		}
		if m.NeedsDiscovery() {
			return "Verify the SSH fingerprint and discover the hardware for the declared Debian machine " + c.InstallTarget(), nil
		}
		if m.Provisioning == nil || m.Hostname == "" {
			return "", errors.New("a pinned first Machine requires its hostname and complete provisioning details")
		}
		return "Check the declared Debian machine and publish the encrypted platform identities", nil
	}
	if _, err := talosconfig.SingleRequest(c); err != nil {
		return "", err
	}
	switch c.Cluster.Trust.Pending {
	case intent.Prepared:
		return "Recheck Debian and authorize a one-time Talos RAM boot", nil
	case intent.Booting:
		return "Verify the current maintenance console fingerprint before approving disk installation", nil
	case intent.Installing:
		return "Observe the installed system and check for a fresh etcd directory without repeating the disk request", nil
	case intent.StartingEtcd:
		return "Observe readiness and bind the authenticated system UID without repeating etcd initialization", nil
	}
	return "", errors.New("unsupported installation checkpoint")
}

func lockCheckout(root string) (*os.File, error) {
	lock, err := os.OpenFile(root, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("use the instance checkout root")
	}
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("another operation owns this checkout")
	}
	return lock, nil
}

// Run takes the checkout lock used by recovery and init, then verifies each
// remote revision independently. Credentials remain owned by the caller so
// the normal observer can continue with the same session after first boot.
func Run(ctx context.Context, root string, c intent.Config, keys *profile.Session) (intent.Config, error) {
	if _, err := Next(c); err != nil {
		return intent.Config{}, err
	}
	if keys == nil || !keys.HasPublisher() {
		return intent.Config{}, errors.New("a Keyring with separate machine, publisher and Flux identities is required")
	}
	lock, err := lockCheckout(root)
	if err != nil {
		return intent.Config{}, err
	}
	defer lock.Close()
	repo, err := gitaccess.OpenCheckout(ctx, root, c)
	if err != nil {
		return intent.Config{}, err
	}
	if err = keys.Verify(root, c); err != nil {
		return intent.Config{}, err
	}
	dir, err := keys.Runtime()
	if err != nil {
		return intent.Config{}, err
	}
	ui, tty, err := privateTerminal()
	if err != nil {
		return intent.Config{}, err
	}
	defer tty.Close()
	git := &journal{checkout: repo, remote: gitaccess.Remote{Directory: repo.Directory(), Profile: dir, URL: c.GitOps.Repository}}
	i := installer{current: c, keys: keys, git: git, ui: ui, ops: realOperations(), connect: operator.Open}
	return i.run(ctx)
}

func (i *installer) run(ctx context.Context) (intent.Config, error) {
	if _, err := Next(i.current); err != nil {
		return intent.Config{}, err
	}
	if err := i.git.synchronize(ctx, i.current, i.ui); err != nil {
		return intent.Config{}, err
	}
	connected := false
	for i.current.NeedsInstallation() {
		if _, err := Next(i.current); err != nil {
			return intent.Config{}, err
		}
		if err := ctx.Err(); err != nil {
			return intent.Config{}, err
		}
		var err error
		trust := i.current.Cluster.Trust
		if !connected && i.connect != nil && (trust.SystemUID != "" || trust.Pending == intent.Installing || trust.Pending == intent.StartingEtcd) {
			var stop func()
			ctx, stop, err = i.connect(ctx, i.current, i.keys)
			if err != nil {
				return intent.Config{}, err
			}
			defer stop()
			connected = true
		}
		switch trust.Pending {
		case "":
			err = i.enroll(ctx)
		case intent.Prepared:
			err = i.boot(ctx)
		case intent.Booting:
			err = i.install(ctx)
		case intent.Installing:
			if i.current.Cluster.Trust.Joining != "" {
				err = i.finishWorker(ctx)
			} else {
				err = i.startEtcd(ctx)
			}
		case intent.StartingEtcd:
			err = i.bind(ctx)
		default:
			return intent.Config{}, errors.New("unknown checkpoint")
		}
		if err != nil {
			return intent.Config{}, err
		}
		if i.current.Cluster.Trust.Pending == "" && i.current.NeedsInstallation() {
			i.debianBoot, i.maintenanceBoot = "", ""
		}
	}
	if err := i.current.Validate(); err != nil {
		return intent.Config{}, err
	}
	if err := i.git.verify(ctx, i.current); err != nil {
		return intent.Config{}, err
	}
	return i.current, nil
}

func (i *installer) verifyCheckpoint(ctx context.Context) error {
	if err := i.keys.Verify(i.git.checkout.Directory(), i.current); err != nil {
		return err
	}
	return i.git.verify(ctx, i.current)
}

// Only the process that published this reservation can dispatch its action.
// After its final remote inspection, the transport must consume verify once
// and immediately before sending. A later invocation cannot recover consent
// from Git, even when it sees the same checkpoint.
func (i *installer) withReservation(previous, phase string, send func(verify func(context.Context) error) error) error {
	reservation := i.git.checkout
	if previous == "" || reservation.Revision() == previous || i.current.Cluster.Trust.Pending != phase {
		return errRevision
	}
	var consumed atomic.Bool
	defer consumed.Store(true)
	return send(func(ctx context.Context) error {
		if !consumed.CompareAndSwap(false, true) || i.git.checkout != reservation || i.current.Cluster.Trust.Pending != phase {
			return errRevision
		}
		return i.verifyCheckpoint(ctx)
	})
}

func (i *installer) advance(ctx context.Context, stage, uid string) error {
	after, ring, err := i.keys.Advance(i.current, stage, uid)
	if err != nil {
		return err
	}
	return i.save(ctx, after, ring)
}

func (i *installer) save(ctx context.Context, after intent.Config, ring intent.Keyring) error {
	if err := i.git.record(ctx, i.current, after, ring); err != nil {
		return err
	}
	i.current = after
	stage := after.Cluster.Trust.Pending
	if stage == "" {
		stage = "ready"
		if after.NeedsInstallation() {
			stage = "next worker " + after.InstallTarget()
		}
	}
	fmt.Fprintf(i.ui.out, "Verified main %s · %s\n", i.git.checkout.Revision(), stage)
	return ctx.Err()
}
