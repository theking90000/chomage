// Package peering reconciles network policy on enrolled Talos machines.
// Member admission additionally uses a trial with automatic rollback.
package peering

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

const rollback = 5 * time.Minute

var (
	errRequest     = errors.New("peer review requires one prepared member and an authenticated cluster")
	errIdentity    = errors.New("existing machine identity or boot changed, review before continuing")
	errObservation = errors.New("cannot establish the live and persistent Talos configuration on the verified boot")
	errActiveOnly  = errors.New("cannot verify the initial Talos configuration without a persistent record, check talosctl get machineconfig for active version 1 and inspect any pending rollback")
	errConflict    = errors.New("unexpected or staged Talos configuration, check for a pending automatic rollback or independent changes")
	errPreview     = errors.New("Talos could not confirm the proposed network change in dry-run mode")
	errUnconfirmed = errors.New("Talos may have accepted the network change, inspect the active and persistent configurations before continuing")
	errTrial       = errors.New("trial did not reach verified persistence, allow the five-minute Talos rollback window before reviewing again")
)

// Review separates installation policy (Git, credentials, operator) from
// the actual Talos RPC protocol. Plan must use the authenticated Key resources.
type Review struct {
	Verify  func(context.Context) error
	Confirm func(context.Context, string, string) error
	Plan    func(context.Context, string, []byte) (talosconfig.PeerChange, error)
}

type snapshot struct {
	boot               string
	active, persistent [32]byte
	activeOnlyVersion  string
}

// Talos can boot from STATE with only the initial active MachineConfig.
// A later version without a persistent record may be a trial or rollback.
func (s snapshot) baseline() error {
	if !intent.UUID(s.boot) {
		return errIdentity
	}
	if s.activeOnlyVersion != "" && s.activeOnlyVersion != "1" {
		return errActiveOnly
	}
	if s.activeOnlyVersion == "" && s.active != s.persistent {
		return errConflict
	}
	return nil
}

func (s snapshot) check(want snapshot) error {
	if s.boot != want.boot {
		return errIdentity
	}
	if s != want {
		return errConflict
	}
	return nil
}

type rollout struct {
	Review
	inspect func(context.Context, string) (snapshot, []byte, error)
	apply   func(context.Context, string, []byte, mode) error
	health  func(context.Context, map[string]bool) error
}

// Converge changes one previously enrolled node at a time. Never use a
// machine configuration read from the network as a write payload.
func Converge(ctx context.Context, c intent.Config, dir string, review Review) error {
	prior, _, err := c.JoinNetworks()
	if err != nil || c.Cluster.Trust.Pending != intent.Prepared || review.Verify == nil || review.Confirm == nil || review.Plan == nil {
		return errRequest
	}
	access, err := observe.InDirectory(prior, dir)
	if err != nil {
		return err
	}
	cl, closeClient, err := open(ctx, prior, access)
	if err != nil {
		return err
	}
	defer closeClient()
	r := rollout{Review: review, inspect: cl.inspect, apply: cl.apply, health: func(ctx context.Context, extended map[string]bool) error {
		return access.CheckMembers(ctx, c, extended)
	}}
	return r.run(ctx, c, prior)
}

func (r rollout) run(ctx context.Context, c, prior intent.Config) error {
	name := c.Cluster.Trust.Joining
	hub := prior.Tunnel.Hub
	names := append([]string{hub}, slices.DeleteFunc(prior.Names(), func(n string) bool { return n == hub })...)
	if err := r.Verify(ctx); err != nil {
		return err
	}
	desc := fmt.Sprintf("Prepare %s for member %s. Verify exclusive administration and console recovery for %s.\nRead their sensitive Talos configuration records in memory, compare with the encrypted Git inventory and request a server dry run where needed. Each write needs a separate confirmation.", c.Tunnel.Name, name, strings.Join(names, ", "))
	if err := r.Confirm(ctx, desc, "review peers "+name); err != nil {
		return err
	}
	if err := r.Verify(ctx); err != nil {
		return err
	}
	// Preflight every previous member before the first write. The snapshot
	// retains hashes only. Partial completion is independently observable.
	start, finish := map[string]snapshot{}, map[string]snapshot{}
	extended := map[string]bool{}
	for _, host := range names {
		now, raw, err := r.inspect(ctx, host)
		if err != nil {
			return fmt.Errorf("%s, %w", host, err)
		}
		if err = now.baseline(); err != nil {
			clear(raw)
			return fmt.Errorf("%s, %w", host, err)
		}
		plan, err := r.Plan(ctx, host, raw)
		clear(raw)
		clear(plan.Payload)
		if err != nil {
			return err
		}
		if now.active != plan.Previous || plan.Desired == ([32]byte{}) {
			return fmt.Errorf("%s, %w", host, errConflict)
		}
		start[host] = now
		extended[host] = now.active == plan.Desired
		finish[host] = now
		if !extended[host] {
			finish[host] = snapshot{boot: now.boot, active: plan.Desired, persistent: plan.Desired}
		}
	}
	if err := r.health(ctx, extended); err != nil {
		return err
	}
	for _, host := range names {
		if extended[host] {
			continue
		}
		if err := r.update(ctx, c, host, start[host], finish[host], extended); err != nil {
			return fmt.Errorf("updating peers on %s, %w", host, err)
		}
	}
	for _, host := range names {
		if err := r.same(ctx, host, finish[host]); err != nil {
			return err
		}
	}
	return r.Verify(ctx)
}

func (r rollout) same(ctx context.Context, host string, want snapshot) error {
	got, raw, err := r.inspect(ctx, host)
	clear(raw)
	if err != nil {
		return err
	}
	return got.check(want)
}

func reviewText(c intent.Config, host string) string {
	name := c.Cluster.Trust.Joining
	h := c.Machines[host]
	peer := c.Tunnel.Peers[name]
	change := fmt.Sprintf("Reconcile WireGuard routes for %s/32 and allow this node's overlay traffic.", peer.Address)
	if host == c.Tunnel.Hub && c.Tunnel.Operator != nil {
		change = fmt.Sprintf("Add WireGuard peer %s with %s/32 for overlay, trust and Kubernetes API traffic. The UDP listener and operator access stay unchanged.", peer.PublicKey, peer.Address)
	} else if host == c.Tunnel.Hub {
		change = fmt.Sprintf("Add WireGuard peer %s with %s/32. Admit UDP from %s/32 at %s and allow its internal overlay, trust and Kubernetes API traffic.", peer.PublicKey, peer.Address, peer.Source, c.Tunnel.Endpoint)
	}
	return fmt.Sprintf("Cluster %s · %s · %s · UUID %s\n%s\nVerify exclusive access and upstream source filtering. Talos will try this change for five minutes and persist it without reboot only after cluster and network verification. A confirmed change survives a restart. Independent recovery requires console access.", c.Cluster.Name, host, h.Address, h.Identity.UUID, change)
}

// A verified trial authorizes only the same payload on the same boot.
// Stop well before automatic rollback to leave time for the final RPC.
func (r rollout) update(ctx context.Context, c intent.Config, host string, start, saved snapshot, extended map[string]bool) error {
	now, raw, err := r.inspect(ctx, host)
	if err != nil {
		return err
	}
	if now != start {
		clear(raw)
		return errConflict
	}
	plan, err := r.Plan(ctx, host, raw)
	clear(raw)
	defer clear(plan.Payload)
	if err != nil {
		return err
	}
	digest, err := talosconfig.ConfigDigest(plan.Payload)
	if err != nil || plan.Previous != start.active || plan.Desired != saved.active || plan.Desired == plan.Previous || digest != plan.Desired {
		return errConflict
	}
	if err = r.Verify(ctx); err != nil {
		return err
	}
	if err = r.same(ctx, host, start); err != nil {
		return err
	}
	if err = r.apply(ctx, host, plan.Payload, preview); err != nil {
		return err
	}
	if err = r.Confirm(ctx, reviewText(c, host), "peer "+host+" "+c.Cluster.Trust.Joining); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = r.health(ctx, extended); err != nil {
		return err
	}
	if err = r.same(ctx, host, start); err != nil {
		return err
	}
	if err = r.Verify(ctx); err != nil {
		return err
	}

	window, cancel := context.WithTimeout(ctx, rollback-time.Minute)
	defer cancel()
	// TRY updates only the active record. Without a persistent record,
	// expect exactly one update from the verified initial version.
	testing := start
	testing.active = plan.Desired
	if start.activeOnlyVersion == "1" {
		testing.activeOnlyVersion = "2"
	}
	if err = r.apply(window, host, plan.Payload, trial); err != nil {
		return errors.Join(errTrial, err, r.same(ctx, host, testing))
	}
	if err = r.same(window, host, testing); err != nil {
		return errors.Join(errTrial, err)
	}
	extended[host] = true
	if err = r.trialHealth(window, extended); err != nil {
		return errors.Join(errTrial, err)
	}
	if err = r.Verify(window); err != nil {
		return errors.Join(errTrial, err)
	}
	if err = r.same(window, host, testing); err != nil {
		return errors.Join(errTrial, err)
	}
	if deadline, _ := window.Deadline(); window.Err() != nil || time.Until(deadline) < 30*time.Second {
		return errors.Join(errTrial, context.DeadlineExceeded)
	}
	if err = r.apply(window, host, plan.Payload, persist); err != nil {
		return errors.Join(err, r.same(ctx, host, saved))
	}
	if err = r.same(ctx, host, saved); err != nil {
		return errors.Join(errUnconfirmed, err)
	}
	return r.health(ctx, extended)
}

func (r rollout) trialHealth(ctx context.Context, extended map[string]bool) error {
	for {
		err := r.health(ctx, extended)
		if !errors.Is(err, observe.ErrJoinPending) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
