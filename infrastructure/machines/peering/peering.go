// Package peering adds one authenticated worker to an existing WireGuard
// network. It only updates previously enrolled machines, before booting the
// worker. The instance checkpoint and active/persistent Talos records suffice
// for recovery on another workstation.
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
	errTool        = errors.New("matching local talosctl required for peer updates")
	errRequest     = errors.New("peer review requires one prepared worker and an authenticated cluster")
	errIdentity    = errors.New("existing machine identity or boot changed, review before continuing")
	errObservation = errors.New("cannot establish the live and persistent Talos configuration on the verified boot")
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
	Plan    func(context.Context, string) (talosconfig.PeerChange, error)
}

type snapshot struct {
	boot               string
	active, persistent [32]byte
}

type rollout struct {
	Review
	inspect func(context.Context, string) (snapshot, error)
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
	desc := fmt.Sprintf("Prepare %s for worker %s. Verify exclusive administration and console recovery for %s.\nRead their sensitive active and persistent Talos configurations in memory, compare with the encrypted Git inventory and request a server dry run where needed. Each write needs a separate confirmation.", c.Tunnel.Name, name, strings.Join(names, ", "))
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
		now, err := r.inspect(ctx, host)
		if err != nil {
			return fmt.Errorf("%s, %w", host, err)
		}
		if now.active != now.persistent || !intent.UUID(now.boot) {
			return fmt.Errorf("%s, %w", host, errConflict)
		}
		plan, err := r.Plan(ctx, host)
		clear(plan.Payload)
		if err != nil {
			return err
		}
		if plan.Previous == plan.Desired || (now.active != plan.Previous && now.active != plan.Desired) {
			return fmt.Errorf("%s, %w", host, errConflict)
		}
		start[host] = now
		finish[host] = snapshot{now.boot, plan.Desired, plan.Desired}
		extended[host] = now.active == plan.Desired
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
	got, err := r.inspect(ctx, host)
	if err != nil {
		return err
	}
	if got.boot != want.boot {
		return errIdentity
	}
	if got != want {
		return errConflict
	}
	return nil
}

func reviewText(c intent.Config, host string) string {
	name := c.Cluster.Trust.Joining
	h := c.Machines[host]
	peer := c.Tunnel.Peers[name]
	change := fmt.Sprintf("Route %s/32 through the hub and allow this node's overlay traffic.", peer.Address)
	if host == c.Tunnel.Hub && c.Tunnel.Operator != nil {
		change = fmt.Sprintf("Add WireGuard peer %s with %s/32 for overlay, trust and Kubernetes API traffic. Check its egress against %s. The UDP listener and operator access stay unchanged.", peer.PublicKey, peer.Address, peer.Source)
	} else if host == c.Tunnel.Hub {
		change = fmt.Sprintf("Add WireGuard peer %s with %s/32. Admit UDP from %s/32 at %s and allow its internal overlay, trust and Kubernetes API traffic.", peer.PublicKey, peer.Address, peer.Source, c.Tunnel.Endpoint)
	}
	return fmt.Sprintf("Cluster %s · %s · %s · UUID %s\n%s\nVerify exclusive access and upstream source filtering. Talos will try this change for five minutes and persist it without reboot only after cluster and network verification. A confirmed change survives a restart. Independent recovery requires console access.", c.Cluster.Name, host, h.Address, h.Identity.UUID, change)
}

// A verified trial authorizes only the same payload on the same boot.
// Stop well before automatic rollback to leave time for the final RPC.
func (r rollout) update(ctx context.Context, c intent.Config, host string, start, saved snapshot, extended map[string]bool) error {
	plan, err := r.Plan(ctx, host)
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
	if err = r.apply(window, host, plan.Payload, trial); err != nil {
		return errors.Join(errTrial, err)
	}
	testing := snapshot{start.boot, plan.Desired, plan.Previous}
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
		return err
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
