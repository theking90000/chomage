package installation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
)

// Only authenticated reads are repeatable. A proof is minted by an observation
// of one installed boot. Its one-shot capability cannot be reconstructed from
// Git.
type proof struct {
	boot  string
	start func(context.Context, instance.Config, func(context.Context) error) error
}

type operations struct {
	replacement func(context.Context, instance.Config, *observe.Profiles, string) (replacement, error)
	removeVoter func(context.Context, instance.Config, observe.Access, uint64) error
	deleteNode  func(context.Context, observe.Access, string, []byte) error
	beforeJoin  func(context.Context, *installer, instance.Config) (string, error)
	machine     func(context.Context, instance.Config, *observe.Profiles, string) (coreapi.Machine, error)
	membership  func(context.Context, instance.Config, *observe.Profiles) (observe.Membership, error)
	probe       hostProbe
	host        hostVerification
	inspect     func(context.Context, debian.Target, []byte) (debian.Facts, error)
	fetch       func(context.Context, artifacts.Release) (string, error)
	boot        func(context.Context, debian.RAMBootRequest, []byte) error
	check       func(context.Context, instance.Config, *observe.Profiles) (proof, error)
	ready       func(context.Context, instance.Config, *observe.Profiles) (string, error)
	members     func(context.Context, instance.Config, *observe.Profiles) error
	joined      func(context.Context, instance.Config, *observe.Profiles) (string, error)
	peers       func(context.Context, instance.Config, *observe.Profiles, peering.Review) error
}

func realOperations() operations {
	return operations{
		replacement: inspectReplacement,
		removeVoter: removeVoter,
		deleteNode: func(ctx context.Context, a observe.Access, host string, body []byte) error {
			_, err := a.Kubernetes(ctx, "DELETE", "/api/v1/nodes/"+host, body, 1<<20)
			return err
		},
		beforeJoin: beforeJoin,
		machine:    observe.InspectMachine, membership: observe.InspectMembership,
		probe: debian.HostFingerprint,
		host:  debian.VerifyHost,
		inspect: func(ctx context.Context, t debian.Target, key []byte) (debian.Facts, error) {
			if t.Identity.UUID == "" || t.Link == "" {
				return debian.Discover(ctx, t, key)
			}
			return debian.Inspect(ctx, t, key)
		},
		fetch: fetch, boot: debian.BootRAM,
		check: func(ctx context.Context, c instance.Config, pair *observe.Profiles) (proof, error) {
			p, err := commission.Check(ctx, c, pair)
			if err != nil {
				return proof{}, err
			}
			return proof{boot: p.BootID(), start: func(ctx context.Context, next instance.Config, verify func(context.Context) error) error {
				return commission.Bootstrap(ctx, next, pair, p, verify)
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
// Transport errors on the state-changing operations are never retried.
func observeUntilReady[T any](ctx context.Context, opts Options, query func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	var zero T
	var last string
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		got, err := query(ctx)
		if !errors.Is(err, commission.ErrPending) && !errors.Is(err, observe.ErrJoinPending) {
			return got, err
		}
		if reason := err.Error(); reason != last {
			opts.step(reason + " (retry in 5s)")
			last = reason
		}
		select {
		case <-ctx.Done():
			return zero, fmt.Errorf("%w, last observation: %v", ctx.Err(), err)
		case <-time.After(5 * time.Second):
		}
	}
}
