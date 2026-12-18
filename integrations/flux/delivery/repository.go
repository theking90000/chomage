package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type repositoryPlan struct {
	objects []kubernetes.Object
	first   int
	summary []string
}

var errBoundary = errors.New("cannot establish the approved repository application boundary, inspect its namespace, roles, credentials and release")
var errRepositoryChanged = errors.New("repository application binding differs from the reviewed scope, verify the existing grant and revoke obsolete Git credentials before changing access")

func (k client) planRepository(ctx context.Context, writer []byte, state reconcile.State) (repositoryPlan, error) {
	var p repositoryPlan
	name, a, ok := k.config.RepositoryClient()
	if !ok {
		if len(writer) != 0 {
			return p, errBoundary
		}
		return p, nil
	}
	if len(writer) > 0 && bytes.Equal(writer, k.approval.identity) {
		return p, errBoundary
	}
	var err error
	p.objects, err = flux.RepositoryResources(k.config, k.approval.identity, writer, k.approval.knownHosts)
	if err != nil {
		return p, err
	}
	p.first, err = k.scanRepository(ctx, p.objects, true)
	if err != nil {
		return p, err
	}
	if err = k.repositoryBoundary(ctx, p.objects, p.first); err != nil {
		return p, err
	}
	if p.first == len(p.objects) {
		return p, nil
	}
	if err = repositoryCapacity(k.config, a, state); err != nil {
		return p, err
	}
	image, _ := a.RepositoryImage()
	p.summary = []string{
		"Isolate " + name + " in " + flux.RepositoryNamespace + " with " + a.Repository.Access + " access to this private Git repository",
		"Approve " + a.Package + " " + a.Version + " · OCI chart " + a.Repository.ChartDigest,
		"Image " + image,
		"The installer can manage this namespace's deployments, network policies and Helm storage Secrets",
		"The runtime can read the two named Flux objects and use the repository reader through a Secret mount",
	}
	if a.Repository.Access == "write" {
		p.summary = append(p.summary, "Mount the separate dashboard writer. Anyone with access to the application can propose and push Git changes")
	}
	if a.Values["tolerateControlPlane"] == true {
		p.summary = append(p.summary, "Allow scheduling on the control plane")
	}
	for _, o := range p.objects[p.first:] {
		p.summary = append(p.summary, (action{object: o, create: true}).description())
	}
	return p, nil
}

// A new workload needs a plausible placement before credentials are issued.
// This is an upper bound on free requests. The scheduler has the final say.
func repositoryCapacity(c intent.Config, app intent.Application, s reconcile.State) error {
	memory := field(app.Values, "resources", "requests", "memory")
	amount, ok := strings.CutSuffix(memory, "Mi")
	mib, err := strconv.ParseInt(amount, 10, 32)
	if !ok || err != nil || mib < 1 || strconv.FormatInt(mib, 10) != amount {
		return errors.New("set an explicit memory request in Mi for the repository application")
	}
	for name, m := range c.Machines {
		node := s.Machines[name]
		if m.Role == "controlplane" && app.Values["tolerateControlPlane"] != true {
			continue
		}
		if cap := node.Memory; node.Ready && node.Healthy && cap != nil && cap.RequestedMiB >= 0 && cap.AllocatableMiB-cap.RequestedMiB >= mib {
			return nil
		}
	}
	return errors.New("no ready worker or explicitly tolerated control plane has enough verified memory headroom for the repository application")
}

// Accept only an exact prefix left by a previous interrupted installation.
// Recreating a missing key underneath an existing workload is unsafe.
func (k client) scanRepository(ctx context.Context, objects []kubernetes.Object, initial bool) (int, error) {
	if k.uids == nil {
		return 0, errConcurrent
	}
	count := 0
	for i, o := range objects {
		live, err := k.get(ctx, o)
		if err != nil {
			return 0, err
		}
		uid := field(live, "metadata", "uid")
		if !initial && k.uids[key(o)] != uid {
			return 0, errConcurrent
		}
		if live == nil {
			continue
		}
		if i != count {
			return 0, errRepositoryChanged
		}
		if change, err := inspect(o, live); err != nil || change != nil {
			return 0, errRepositoryChanged
		}
		k.uids[key(o)] = uid
		count++
	}
	return count, nil
}

// Permission for the regular Git binding, even a persistent grant, can
// never authorize the creation of a repository-capable workload.
func (k client) deliverRepository(ctx context.Context, p repositoryPlan, confirm Confirm, planOnly bool, out *Result) error {
	if len(p.objects) == 0 {
		return k.checkRetainedAccess(ctx)
	}
	if p.first < len(p.objects) {
		out.Proposed = append(out.Proposed, p.summary...)
		if planOnly {
			return nil
		}
		if confirm == nil || !confirm(k.config, k.revision, slices.Clone(p.summary)) {
			return errors.New("separate consent is required to delegate repository access")
		}
		var err error
		if k.approval.readOnly || k.approval.oneRun {
			k.approval, err = k.approval.authorizedOnce(k.config)
		}
		if err != nil {
			return err
		}
		// A standing delivery grant cannot extend this separate decision.
		// Cap the local copy checked again at dispatch after Git and API reads.
		expires := time.Now().Add(5 * time.Minute)
		if k.approval.grant.Expires.Before(expires) {
			expires = k.approval.grant.Expires
		}
		k.approval.grant.Expires = expires
		for index := p.first; index < len(p.objects); index++ {
			o := p.objects[index]
			if index > 1 {
				if err = k.awaitChart(ctx, p.objects[1], expires); err != nil {
					return err
				}
			}
			if err = k.checkRepositoryStep(ctx, p, index, expires); err != nil {
				return err
			}
			if err = k.submit(ctx, action{object: o, create: true}); err != nil {
				return err
			}
			out.Applied = append(out.Applied, "verified "+(action{object: o, create: true}).description())
		}
	}
	for {
		pending, err := k.repositoryReady(ctx, p)
		if err != nil {
			return err
		}
		out.Pending = pending
		if pending == "" || planOnly {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("repository application readiness unconfirmed, check the selected chart and rollout")
		case <-time.After(5 * time.Second):
		}
	}
}

func (k client) awaitChart(ctx context.Context, source kubernetes.Object, expires time.Time) error {
	for {
		live, err := k.stable(ctx, source)
		if err != nil {
			return err
		}
		if diff, e := inspect(source, live); e != nil || diff != nil {
			return errRepositoryChanged
		}
		if current(live, source.Kind, "") {
			return nil
		}
		if !time.Now().Before(expires) {
			return errors.New("OCI chart digest unavailable, check publication and registry access before retrying")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func (k client) checkRepositoryStep(ctx context.Context, p repositoryPlan, index int, expires time.Time) error {
	if err := k.approval.valid(k.config); err != nil {
		return err
	}
	if err := k.checkUID(ctx); err != nil {
		return err
	}
	current, err := k.scanRepository(ctx, p.objects, false)
	if err != nil {
		return err
	}
	if current != index {
		return errConcurrent
	}
	// Creating a Role or ServiceAccount can activate an existing binding.
	// Verify the full namespace boundary before every write.
	if err = k.repositoryBoundary(ctx, p.objects, index); err != nil {
		return err
	}
	pending, e := k.postconditions(ctx, k.revision)
	if e != nil || pending != "" {
		return errors.New("the active Git delivery binding changed before repository delegation")
	}
	if !time.Now().Before(expires) {
		return errors.New("repository access approval expired")
	}
	return nil
}

// An existing, approved client continues to be managed by the Helm controller.
// Validate both source revisions, then the release against the exact desired spec.
func (k client) repositoryReady(ctx context.Context, p repositoryPlan) (string, error) {
	if err := k.checkUID(ctx); err != nil {
		return "", err
	}
	revision := k.fluxRevision(k.revision)
	for _, o := range p.objects {
		live, err := k.stable(ctx, o)
		if err != nil {
			return "", err
		}
		if diff, e := inspect(o, live); e != nil || diff != nil {
			return "", errRepositoryChanged
		}
		if fluxKind(o.Kind) && !current(live, o.Kind, revision) {
			return "waiting for repository application " + o.Kind, nil
		}
	}
	if err := k.repositoryBoundary(ctx, p.objects, len(p.objects)); err != nil {
		return "", err
	}
	expected := flux.RepositoryRelease(k.config)
	live, err := k.get(ctx, expected)
	if err != nil {
		return "", err
	}
	if live == nil {
		return "waiting for the isolated HelmRelease", nil
	}
	want, err := declared(expected)
	if err != nil {
		return "", err
	}
	if !reflect.DeepEqual(child(live, "spec"), child(want, "spec")) || field(live, "metadata", "labels", "kustomize.toolkit.fluxcd.io/name") != flux.RepositoryBinding ||
		field(live, "metadata", "labels", "kustomize.toolkit.fluxcd.io/namespace") != k.config.GitOps.SyncNamespace {
		return "", errBoundary
	}
	_, a, _ := k.config.RepositoryClient()
	digest := a.Repository.ChartDigest
	if !current(live, "HelmRelease", digest) {
		return "waiting for the pinned repository application release", nil
	}
	if field(live, "status", "lastAttemptedRevision") != a.Version+"+"+strings.TrimPrefix(digest, "sha256:")[:12] {
		return "", fmt.Errorf("published OCI chart differs from version %s and its reviewed digest", a.Version)
	}
	// The release may have spent minutes waiting for its chart or rollout.
	// Confirm that its underlying Git source and ordinary binding still match.
	return k.postconditions(ctx, k.revision)
}
