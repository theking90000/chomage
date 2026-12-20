package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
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
		// A plan with unrelated drift may return before final verification.
		// Report a retained grant before accepting any proposed writes.
		return p, k.checkRetainedAccess(ctx)
	}
	if len(writer) > 0 && bytes.Equal(writer, k.credentials.identity) {
		return p, errBoundary
	}
	var err error
	p.objects, err = flux.RepositoryResources(k.config, k.credentials.identity, writer, k.credentials.knownHosts, k.registryAuth[k.config.Registries[a.Package.Registry].Credential])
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
	path, _ := k.config.PackagePath(a.Package)
	p.summary = []string{
		"Isolate " + name + " in " + flux.RepositoryNamespace + " with " + a.Repository.Access + " access to this private Git repository",
		"Approve " + path + " " + a.Version + " · OCI chart " + a.Repository.ChartDigest,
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

// Revalidate the exact source independently after core delivery. The
// repository client can only receive the access declared in this revision.
func (k client) deliverRepository(ctx context.Context, p repositoryPlan, planOnly bool, out *Result) error {
	if len(p.objects) == 0 {
		return k.checkRetainedAccess(ctx)
	}
	if p.first < len(p.objects) {
		out.Proposed = append(out.Proposed, p.summary...)
		if planOnly {
			return nil
		}
		if err := k.checkSource(ctx); err != nil {
			return err
		}
		// Bound the entire delegation, including a stalled OCI fetch.
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		chart := slices.IndexFunc(p.objects, func(o kubernetes.Object) bool { return o.Kind == "OCIRepository" })
		if chart < 0 {
			return errBoundary
		}
		for index := p.first; index < len(p.objects); index++ {
			o := p.objects[index]
			if index > chart {
				if err := k.awaitChart(writeCtx, p.objects[chart]); err != nil {
					return err
				}
			}
			if err := k.checkRepositoryStep(writeCtx, p, index); err != nil {
				return err
			}
			if err := k.submit(writeCtx, action{object: o, create: true}); err != nil {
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
		if pending == "" || planOnly {
			out.Pending = pending
			return nil
		}
		select {
		case <-ctx.Done():
			return deliveryState{"repository application readiness unconfirmed, check the selected chart and rollout", unknown}
		case <-time.After(5 * time.Second):
		}
	}
}

func (k client) awaitChart(ctx context.Context, source kubernetes.Object) error {
	waited := false
	for {
		live, err := k.stable(ctx, source)
		if err != nil {
			return err
		}
		if diff, e := inspect(source, live); e != nil || diff != nil {
			return errRepositoryChanged
		}
		if current(live, source.Kind, "") {
			if waited {
				return k.checkSource(ctx)
			}
			return nil
		}
		if state := fluxWait(live, "repository application chart"); state.stop != "" {
			return state
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("repository chart digest unconfirmed before delegation, %w", ctx.Err())
		case <-time.After(5 * time.Second):
			waited = true
		}
	}
}

func (k client) checkRepositoryStep(ctx context.Context, p repositoryPlan, index int) error {
	if err := k.checkScope(); err != nil {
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
	pending, err := k.postconditions(ctx, k.revision)
	if err != nil {
		return err
	}
	if pending != "" {
		return errors.New("the active Git delivery binding changed before repository delegation")
	}
	return ctx.Err()
}

// An existing, approved client continues to be managed by the Helm controller.
// Validate both source revisions, then the release against the exact desired spec.
func (k client) repositoryReady(ctx context.Context, p repositoryPlan) (string, error) {
	if err := k.checkUID(ctx); err != nil {
		return "", err
	}
	revision := k.fluxRevision(k.revision)
	var release kubernetes.Fields
	for _, o := range p.objects {
		live, err := k.stable(ctx, o)
		if err != nil {
			return "", err
		}
		if diff, e := inspect(o, live); e != nil || diff != nil {
			return "", errRepositoryChanged
		}
		if o.Kind == "HelmRelease" {
			release = live
		}
		if fluxKind(o.Kind) && !current(live, o.Kind, revision) {
			return fluxWait(live, "repository application "+o.Kind).progress()
		}
	}
	if err := k.repositoryBoundary(ctx, p.objects, len(p.objects)); err != nil {
		return "", err
	}
	_, a, _ := k.config.RepositoryClient()
	digest := a.Repository.ChartDigest
	if !current(release, "HelmRelease", digest) {
		return fluxWait(release, "the pinned repository application release").progress()
	}
	if !chartVersionMatches(release, a.Version, digest) {
		return "", fmt.Errorf("published OCI chart differs from version %s and its reviewed digest", a.Version)
	}
	// The release may have spent minutes waiting for its chart or rollout.
	// Confirm that its underlying Git source and ordinary binding still match.
	return k.postconditions(ctx, k.revision)
}

func chartVersionMatches(release kubernetes.Fields, version, digest string) bool {
	return intent.Digest(digest) && field(release, "status", "lastAttemptedRevision") == version+"+"+strings.TrimPrefix(digest, "sha256:")[:12]
}
