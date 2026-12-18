package installation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/machines/maintenance"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

// Only authenticated reads are repeatable. A proof is minted by an observation
// of one installed boot. Its one-shot capability cannot be reconstructed from
// an installation checkpoint.
type proof struct {
	boot  string
	start func(context.Context, intent.Config, func(context.Context) error) error
}

type operations struct {
	probe       hostProbe
	host        hostVerification
	inspect     func(context.Context, debian.Target, []byte) (debian.Facts, error)
	fetch       func(context.Context, artifacts.Release) (string, error)
	boot        func(context.Context, debian.RAMBootRequest, []byte) error
	maintenance func(context.Context, intent.Config, string) (maintenance.Facts, error)
	install     func(context.Context, intent.Config, string, []byte, maintenance.Approval) error
	check       func(context.Context, intent.Config, string) (proof, error)
	ready       func(context.Context, intent.Config, string) (string, error)
	members     func(context.Context, intent.Config, string) error
	joined      func(context.Context, intent.Config, string) (string, error)
	peers       func(context.Context, intent.Config, string, peering.Review) error
}

func realOperations() operations {
	return operations{
		probe: debian.HostFingerprint,
		host:  debian.VerifyHost,
		inspect: func(ctx context.Context, t debian.Target, key []byte) (debian.Facts, error) {
			if t.Identity.UUID == "" {
				return debian.Discover(ctx, t, key)
			}
			return debian.Inspect(ctx, t, key)
		},
		fetch: fetch, boot: debian.BootRAM,
		maintenance: maintenance.Inspect, install: maintenance.Apply,
		check: func(ctx context.Context, c intent.Config, dir string) (proof, error) {
			p, err := commission.Check(ctx, c, dir)
			if err != nil {
				return proof{}, err
			}
			return proof{boot: p.BootID(), start: func(ctx context.Context, next intent.Config, verify func(context.Context) error) error {
				return commission.Bootstrap(ctx, next, dir, p, verify)
			}}, nil
		},
		ready:   commission.Ready,
		members: checkExisting,
		joined:  joined,
		peers:   peering.Converge,
	}
}

func fetch(ctx context.Context, release artifacts.Release) (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return "", artifacts.ErrCache
	}
	dir := filepath.Join(base, "chomage", "talos")
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	for _, asset := range []artifacts.Asset{release.Kernel, release.Initramfs} {
		if _, err := artifacts.Fetch(ctx, dir, asset); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// Only the read-only post-installation calls can use this polling helper.
// Transport errors on the three state-changing operations are never retried.
func observeUntilReady[T any](ctx context.Context, query func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	var zero T
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		got, err := query(ctx)
		if !errors.Is(err, commission.ErrPending) && !errors.Is(err, observe.ErrJoinPending) {
			return got, err
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}
