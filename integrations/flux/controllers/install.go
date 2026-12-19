// Package controllers installs Flux from pinned manifests and can enroll
// Helm on the exact owned two-controller release. It never adopts resources,
// deletes them, upgrades a release or creates a Git binding.
package controllers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type Options struct {
	Step, Detail func(string)
	Access       observe.Access
	Helm         bool
	PlanOnly     bool
	Authorize    func(config intent.Config, changes []string) bool
}

type Result struct {
	Proposed []string `json:"proposed,omitempty"`
	Applied  []string `json:"applied,omitempty"`
	Pending  string   `json:"pending,omitempty"`
	Verified bool     `json:"verified"`
}

var (
	errPlatform = errors.New("fully bound healthy platform with matching versions and identity required")
	errCapacity = errors.New("insufficient or unknown allocatable memory for the remaining Flux controllers")
	errChanged  = errors.New("Flux installation changed concurrently, inspect and rerun bootstrap")
)

// Run validates the dedicated profile, checks live platform evidence and
// creates missing resources in dependency order.
// A callback approves a single plan. PlanOnly sends only read requests.
func Run(ctx context.Context, c intent.Config, opts Options) (Result, error) {
	if c.Validate() != nil || !intent.UUID(c.Cluster.Trust.SystemUID) || c.Cluster.Flux != Version {
		return Result{}, errPlatform
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	docs, err := export(ctx, c.Cluster.Trust.SystemUID, opts.Helm)
	if err != nil {
		return Result{}, err
	}
	a := opts.Access
	if err := a.Recheck(c); err != nil {
		return Result{}, err
	}
	return install(ctx, client{c: c, access: a}, c, opts, docs)
}

func preflight(ctx context.Context, k cluster, c intent.Config, remaining []object) error {
	state, err := k.state(ctx)
	if err != nil {
		return err
	}
	return checkPlatform(c, state, remaining)
}

func checkPlatform(c intent.Config, state reconcile.State, remaining []object) error {
	if state.SystemUID != c.Cluster.Trust.SystemUID || state.Flux.Version != "" && state.Flux.Version != Version ||
		len(state.Machines) != len(c.Machines) {
		return errPlatform
	}
	for name := range c.Machines {
		if state.Machines[name].Phase != reconcile.Installed {
			return errPlatform
		}
	}
	plan := reconcile.Compare(c, state)
	for _, f := range append(plan.Blockers, plan.Changes...) {
		// Before installation there cannot be complete Flux evidence.
		// All other observations still have to be healthy.
		if f.Target != "flux" || f.Code != "unknown" && f.Code != "repair-flux" {
			return errPlatform
		}
	}
	var need int64
	for _, o := range remaining {
		if o["kind"] == "Deployment" {
			need++
		}
	}
	for _, m := range state.Machines {
		if need == 0 {
			break
		}
		mem := m.Memory
		if mem == nil || mem.RequestedMiB < 0 || mem.AllocatableMiB < mem.RequestedMiB {
			continue
		}
		need -= min(need, (mem.AllocatableMiB-mem.RequestedMiB)/64)
	}
	if need > 0 {
		return fmt.Errorf("%w, short by %d controller slot(s) of 64 MiB", errCapacity, need)
	}
	return nil
}

func describe(doc object) string {
	change := "create " + id(doc)
	if child(doc, "roleRef")["name"] == "cluster-admin" {
		var subjects []string
		for _, entry := range array(doc, "subjects") {
			s := entry.(object)
			subjects = append(subjects, field(s, "name"))
		}
		change += " granting cluster-admin to " + strings.Join(subjects, ", ")
	}
	return change
}

// Refuse any mutation by admission beyond known API defaults, before and
// after the real create. A conflict is never converted into an update.
func submit(ctx context.Context, k cluster, systemUID, nsUID string, o object, guard func() error) (string, error) {
	uids, err := createBatch(ctx, k, systemUID, nsUID, []object{o}, guard)
	return uids[0], err
}

// Preview the whole group before applying any of it. Namespace identity
// is checked at both boundaries. Only independent objects run together.
func createBatch(ctx context.Context, k cluster, systemUID, nsUID string, docs []object, guard func() error) ([]string, error) {
	uids := make([]string, len(docs))
	for _, preview := range []bool{true, false} {
		if !preview && guard != nil {
			if err := guard(); err != nil {
				return uids, err
			}
		}
		if err := checkUID(ctx, k, systemUID, nsUID); err != nil {
			return uids, err
		}
		err := kubernetes.Parallel(ctx, len(docs), func(i int) error {
			doc := docs[i]
			want := bind(doc, nsUID)
			got, err := k.create(ctx, want, preview)
			if err != nil {
				return fmt.Errorf("cannot confirm creation of %s, %w", id(doc), err)
			}
			if diff := mismatch(want, got, field(doc, "kind")); diff != "" {
				return fmt.Errorf("%s differs at %q, %w", id(doc), diff, errForeign)
			}
			if !preview {
				if !owns(got) {
					return errForeign
				}
				uids[i] = field(child(got, "metadata"), "uid")
			}
			return nil
		})
		if err != nil {
			return uids, err
		}
	}
	return uids, nil
}

func refresh(ctx context.Context, k cluster, c intent.Config, docs []object, previous snapshot) (snapshot, error) {
	for {
		live, err := inventory(ctx, k, c.Cluster.Trust.SystemUID)
		if err != nil {
			return snapshot{}, err
		}
		s, err := inspectInitial(ctx, k, c, live, docs)
		if err != nil {
			return s, err
		}
		if !maps.Equal(s.uids, previous.uids) {
			return s, errChanged
		}
		if s.pending == "" || len(s.uids) < len(docs) && !s.schemaPending {
			return s, nil
		}
		select {
		case <-ctx.Done():
			return s, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func install(ctx context.Context, k cluster, c intent.Config, opts Options, docs []object) (Result, error) {
	var out Result
	uid := c.Cluster.Trust.SystemUID
	live, err := inventory(ctx, k, uid)
	if err != nil {
		return out, err
	}
	if opts.Helm && c.Charts != "" && c.GitOps != nil &&
		child(live["Namespace/"+namespace], "metadata", "annotations")[exportAnnotation] == "sha256:"+baseHash {
		base, err := export(ctx, uid, false)
		if err != nil {
			return out, err
		}
		return enroll(ctx, k, c, opts, base, docs, live)
	}
	s, err := inspectInitial(ctx, k, c, live, docs)
	if err != nil {
		return out, err
	}
	remaining := s.missing
	if len(remaining) == 0 && s.pending == "" {
		out.Verified = true
		return out, nil
	}
	if err = preflight(ctx, k, c, remaining); err != nil {
		return out, err
	}
	for _, o := range remaining {
		out.Proposed = append(out.Proposed, describe(o))
	}
	out.Pending = s.pending
	if opts.PlanOnly {
		out.Verified = len(remaining) == 0 && s.pending == ""
		return out, nil
	}
	if len(remaining) > 0 {
		if opts.Authorize == nil || !opts.Authorize(c, slices.Clone(out.Proposed)) {
			return out, errors.New("explicit approval is required for the initial Flux controller installation")
		}
		if err = preflight(ctx, k, c, remaining); err != nil {
			return out, err
		}
	}
	// The pinned export puts the namespace first, then prerequisites,
	// cluster-wide grants, and finally the controller Deployments.
	for len(remaining) > 0 {
		kind := field(remaining[0], "kind")
		n := 1
		for n < len(remaining) && remaining[n]["kind"] == kind {
			n++
		}
		group := remaining[:n]
		if len(out.Applied) == 0 || kind == "ClusterRoleBinding" || kind == "Deployment" {
			s, err = refresh(ctx, k, c, docs, s)
			out.Pending = s.pending
			if err != nil {
				return out, err
			}
		}
		if opts.Step != nil {
			opts.Step(fmt.Sprintf("Creating Flux %s (%d)", kind, n))
		}
		if opts.Detail != nil {
			for _, o := range group {
				opts.Detail(describe(o))
			}
		}
		uids, e := createBatch(ctx, k, uid, s.namespaceUID(), group, nil)
		for i, created := range uids {
			if created != "" {
				s.uids[id(group[i])] = created
				out.Applied = append(out.Applied, describe(group[i]))
			}
		}
		if e != nil {
			return out, e
		}
		remaining = remaining[n:]
	}
	s, err = refresh(ctx, k, c, docs, s)
	out.Pending = s.pending
	if err != nil {
		return out, err
	}
	if err = checkUID(ctx, k, uid, s.namespaceUID()); err != nil {
		return out, err
	}
	out.Verified = true
	return out, nil
}
