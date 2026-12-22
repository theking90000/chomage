package main

import (
	"context"
	"fmt"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking/management"
	"github.com/theking90000/chomage/integrations/flux/delivery"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

type liveSession struct {
	bundle  delivery.BundleCheck
	source  gitaccess.Source
	profile *profile.Session

	gitDir string
	keys   coreapi.KeySet
}

func (cmd command) runLive(ctx context.Context, desired instance.Config, keys coreapi.KeySet) int {
	if cmd.debug {
		var counts observe.HTTPCounts
		ctx = counts.WithContext(ctx)
		defer func() { cmd.detail(counts.String()) }()
	}
	if keys == nil || desired.GitOps == nil {
		fmt.Fprintln(cmd.errOut, "Missing the encrypted Key resources. Use the complete private checkout.")
		return 1
	}
	cmd.detail("Checking the local Git checkout")
	repo, err := gitaccess.OpenCheckout(ctx, cmd.path, desired)
	if err != nil {
		fmt.Fprintln(cmd.errOut, "Reconciliation requires a clean main checkout. Commit and push your edits.", err)
		return 1
	}
	cmd.step("Unlocking and verifying encrypted keys")
	session, err := profile.OpenDesired(ctx, cmd.path, desired)
	if err != nil {
		fmt.Fprintln(cmd.errOut, "Cannot unlock the instance,", err)
		return 1
	}
	defer session.Close()
	cmd.detail("Preparing Talos and Kubernetes credentials")
	base, err := session.Bootstrap(ctx)
	if err != nil {
		fmt.Fprintln(cmd.errOut, "Stopped,", err)
		return 1
	}
	cmd.detail("Opening the WireGuard transport")
	ctx, stop, err := management.Open(ctx, base, session)
	if err != nil {
		return cmd.stopped(err)
	}
	defer stop()
	gateway, apiErr := management.SelectForEnrollment(ctx, base)
	if apiErr != nil {
		// Loss of Kubernetes alone says nothing about etcd quorum.
		gateway, err = management.Select(ctx, base, 50000)
		if err != nil {
			return cmd.stopped(fmt.Errorf("insufficient evidence for quorum, %w. %w", err, apiErr))
		}
	}
	base, err = session.SelectGateway(ctx, gateway)
	if err != nil {
		return cmd.stopped(err)
	}
	if apiErr != nil {
		return cmd.diagnose(ctx, base, session.Clients(), apiErr)
	}
	reader, err := session.Reader()
	if err != nil {
		fmt.Fprintln(cmd.errOut, "Stopped,", err)
		return 1
	}

	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: reader, URL: desired.GitOps.Repository}
	head, closeReader := remote.ReaderSession()
	defer closeReader()
	live := liveSession{source: repo.Source(desired, head), profile: session, gitDir: reader.Dir, keys: keys}
	return cmd.reconcile(ctx, live, base)
}

func (cmd command) diagnose(ctx context.Context, c instance.Config, pair *observe.Profiles, cause error) int {
	if len(c.ControlPlanes()) < 2 || ctx.Err() != nil {
		return cmd.stopped(cause)
	}
	health, err := observe.ControlPlaneHealth(ctx, c, pair)
	if err != nil {
		return cmd.stopped(fmt.Errorf("insufficient evidence for quorum, verify Talos identity and voting membership (%v). %w", err, cause))
	}
	return cmd.stopped(fmt.Errorf("%s. %w", health.String(), cause))
}
