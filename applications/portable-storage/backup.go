package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/theking90000/chomage/applications/backup/config"
	"github.com/theking90000/chomage/applications/backup/restic"
	"golang.org/x/sys/unix"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type repository struct {
	env    []string
	pin    string
	report *restic.Report
}

// Ask Credentials for delivery only inside the driver namespace. Nodes never
// need read access to unrelated Secrets in the operator namespace.
func (s store) requestCredential(ctx context.Context, v *volume) error {
	r, err := s.get(ctx, repositories, v.Spec.Policy.Backup.Repository)
	if err != nil {
		return err
	}
	if !ready(r) || str(r, "status", "repositoryID") != v.Spec.RepositoryID {
		return errors.New("repository not verified")
	}
	api := s.client.Resource(res("", "secrets")).Namespace(namespace)
	name := "repository-" + string(r.GetUID())
	ref := str(r, "spec", "credentialRef", "name")
	o, err := api.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		o = &object{Object: fields{"apiVersion": "v1", "kind": "Secret"}}
		o.SetName(name)
		o.SetNamespace(namespace)
		o.SetAnnotations(map[string]string{"credentials.chomage.dev/repository": ref})
		o.SetOwnerReferences([]meta.OwnerReference{{APIVersion: r.GetAPIVersion(), Kind: r.GetKind(), Name: r.GetName(), UID: r.GetUID(), Controller: new(true)}})
		_, err = api.Create(ctx, o, meta.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if !meta.IsControlledBy(o, r) || o.GetAnnotations()["credentials.chomage.dev/repository"] != ref {
		return errors.New("credential conflict")
	}
	return nil
}

func (s store) repository(ctx context.Context, v *volume) (repository, error) {
	r, err := s.get(ctx, repositories, v.Spec.Policy.Backup.Repository)
	if err != nil {
		return repository{}, err
	}
	url := str(r, "spec", "url")
	if !ready(r) || !config.ValidEndpoint(url) || str(r, "status", "repositoryID") != v.Spec.RepositoryID {
		return repository{}, errors.New("repository unavailable or replaced")
	}
	secret, err := s.client.Resource(res("", "secrets")).Namespace(namespace).Get(ctx, "repository-"+string(r.GetUID()), meta.GetOptions{})
	if err != nil || !meta.IsControlledBy(secret, r) || secret.GetAnnotations()["credentials.chomage.dev/repository"] != str(r, "spec", "credentialRef", "name") {
		return repository{}, errors.New("repository credential unavailable")
	}
	raw, err := base64.StdEncoding.DecodeString(str(secret, "data", "repository"))
	if err != nil {
		return repository{}, errors.New("invalid repository secret")
	}
	env, err := restic.Environment(url, raw)
	if err != nil {
		return repository{}, err
	}
	repo := repository{env: env, pin: v.Spec.RepositoryID}
	return repo, repo.verify(ctx)
}
func (r repository) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "restic", append([]string{"--no-cache", "--json", "--retry-lock=30s"}, args...)...)
	cmd.Env = r.env
	cmd.Dir = dir
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("restic %s failed", args[0])
	}
	return b, nil
}
func (r repository) verify(ctx context.Context) error {
	b, err := r.run(ctx, "", "cat", "config")
	if err != nil {
		return err
	}
	var c struct{ ID string }
	if json.Unmarshal(b, &c) != nil || c.ID != r.pin {
		return errors.New("repository pin mismatch")
	}
	return nil
}
func (r repository) backup(ctx context.Context, dir string, v *volume) (string, error) {
	// The encrypted snapshot carries the immutable recovery contract so it
	// remains discoverable even if the cluster is lost.
	spec, _ := json.Marshal(v.Spec)
	result := r.execute(ctx, "Backup", dir, "backup", "--host", v.Name, "--one-file-system", "--tag", "generation="+fmt.Sprint(v.State.Placement.Epoch), "--tag", "contract="+base64.RawURLEncoding.EncodeToString(spec), ".")
	if result.Reason != "Completed" || !digest.MatchString(result.Snapshot) {
		return "", errors.New(result.Reason)
	}
	if _, err := r.run(ctx, "", "cat", "snapshot", result.Snapshot); err != nil {
		return "", err
	}
	if _, err := r.run(ctx, "", "check"); err != nil {
		return "", err
	}
	return result.Snapshot, nil
}
func (r repository) execute(ctx context.Context, kind, dir string, args ...string) restic.Report {
	result := restic.Run(ctx, kind, dir, r.env, append([]string{"--json", "--no-cache", "--retry-lock=30s"}, args...), os.Stdout)
	// With --delete and --verify, Restic reports unchanged cached files as skipped.
	if kind == "Restore" && result.Reason == "FilesSkipped" && result.ExitCode == 0 {
		result.Reason = "Completed"
	}
	if r.report != nil {
		*r.report = result
	}
	return result
}
func (r repository) restore(ctx context.Context, dir, id string) error {
	if !digest.MatchString(id) {
		return errors.New("invalid snapshot")
	}
	result := r.execute(ctx, "Restore", "", "restore", id, "--target", dir, "--verify", "--delete")
	if result.Reason != "Completed" {
		return errors.New(result.Reason)
	}
	return nil
}

// Only the node owning this pool may prepare a private generation. Reject
// symlinks, nested mounts and the host directory left by a missing mount.
func (s *server) directory(ctx context.Context, v *volume, c copyInfo, create bool) (string, error) {
	p, err := s.get(ctx, pools, c.Pool)
	if err != nil {
		return "", err
	}
	root, err := existingRoot(p, v, c, s.node)
	if err != nil {
		return "", err
	}

	ok, err := mounted(root)
	if err != nil || !ok {
		return "", errors.New("pool filesystem not mounted")
	}
	dir := root
	for _, part := range []string{"portable", v.Spec.Namespace, v.Name, strconv.FormatInt(c.Epoch, 10)} {
		if part == "" || part == ".." || part == "." || filepath.Base(part) != part {
			return "", errors.New("invalid path component")
		}
		dir = filepath.Join(dir, part)
		if create {
			if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
		}
		ok, err = mounted(dir)
		if err != nil {
			return "", err
		}
		if ok {
			return "", errors.New("nested mount")
		}
	}
	return dir, nil
}
func hasRoom(dir string, n int64) bool {
	var st unix.Statfs_t
	return unix.Statfs(dir, &st) == nil && st.Bavail*uint64(st.Bsize) >= uint64(n)
}
func (s *server) prepare(ctx context.Context, v *volume, dir string, now int64, report *restic.Report) error {
	x := &v.State
	if x.Backup == "" {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			return errors.New("new volume directory not empty")
		}
		if !hasRoom(dir, v.Spec.Bytes) {
			return errors.New("insufficient free space")
		}
		return nil
	}
	repo, err := s.repository(ctx, v)
	repo.report = report
	if err != nil {
		return err
	}
	// Copy only from a clean generation. Restore still verifies the contents
	// against the pinned snapshot before allowing publication.
	reused := false
	for i, c := range x.Cache {
		if c.UID != x.Placement.UID || !reusable(*x, c, now) {
			continue
		}
		old, e := s.directory(ctx, v, c, false)
		if e == nil {
			reused = true
			if err = unix.Rename(old, dir); err != nil {
				return err
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		x.Cache = slices.Delete(x.Cache, i, i+1)
		break
	}
	if !reused && !restoreFits(dir, v.Spec.Bytes) {
		return errors.New("insufficient restore space")
	}
	return repo.restore(ctx, dir, x.Backup)
}

// Restic reuses verified files in a private, unpublished generation.
// A partial restore already occupies part of the requested capacity.
// On retry let Restic check writes and verify the resulting snapshot.
func restoreFits(dir string, n int64) bool {
	if hasRoom(dir, n) {
		return true
	}
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	names, err := f.Readdirnames(1)
	return err == nil && len(names) > 0
}

func (s *server) work(ctx context.Context, v *volume, now int64) error {
	x := &v.State
	if x.Placement.Node == s.node && (x.Staged || len(x.Mounts) > 0) {
		changed, err := s.repairMounts(ctx, v)
		if changed || err != nil {
			return err
		}
	}
	evicted, err := s.evict(ctx, v, now, func(c copyInfo) error {
		dir, err := s.directory(ctx, v, c, false)
		if err != nil {
			return err
		}
		return os.RemoveAll(dir)
	})
	if evicted || err != nil {
		return err
	}
	if x.Placement.Node != s.node || x.Lost != 0 {
		return nil
	}
	switch x.Phase {
	case "Attaching", "Detaching":
	case "Attached":
		if now-x.Completed < seconds(v.Spec.Policy.Backup.Interval) {
			return nil
		}
	default:
		return nil
	}
	if x.Receipt != nil {
		return nil
	}
	err = s.observedTransfer(ctx, v, now)
	if err != nil && !apierrors.IsConflict(err) {
		// Re-read before reporting. Never publish partially prepared state.
		fresh, e := s.load(ctx, v.Name)
		if e == nil && fresh.ResourceVersion == v.ResourceVersion && fresh.State.Reason != "TransferFailed" {
			fresh.State.Reason = "TransferFailed"
			_ = s.save(ctx, fresh)
		}
	}
	return err
}

// Only mutate the working copy. observedTransfer commits the placement
// and its reporting receipt in one versioned update.
func (s *server) transfer(ctx context.Context, v *volume, now int64, report *restic.Report) error {
	x := &v.State
	dir, err := s.directory(ctx, v, x.Placement, x.Phase == "Attaching")
	if err != nil {
		return err
	}
	if x.Phase == "Attaching" {
		if err = s.prepare(ctx, v, dir, now, report); err != nil {
			return err
		}
		x.Phase = "Attached"
		return nil
	}
	if x.Phase == "Detaching" && !x.unused() {
		return errors.New("writer remains")
	}
	r, err := s.repository(ctx, v)
	r.report = report
	if err != nil {
		return err
	}
	id, err := r.backup(ctx, dir, v)
	if err != nil {
		return err
	}
	now = time.Now().Unix()

	x.Backup = id
	x.Completed = now
	if x.Phase == "Detaching" {
		c := x.Placement
		c.Snapshot = id
		c.Until = now + seconds(v.Spec.Policy.Cache.Retention)
		x.Cache = append(x.Cache, c)
		x.release()
	}
	return nil
}

func (r repository) proveReadable(ctx context.Context, id string) error {
	if !digest.MatchString(id) {
		return errors.New("missing snapshot")
	}
	if err := r.verify(ctx); err != nil {
		return err
	}
	// Stream the full tree to a discard sink. A metadata-only check cannot
	// detect an unreadable data pack. No file names or bytes enter logs.
	cmd := exec.CommandContext(ctx, "restic", "--no-cache", "--retry-lock=30s", "dump", id, "/")
	cmd.Env = r.env
	if err := cmd.Run(); err != nil {
		return errors.New("snapshot unreadable")
	}
	return nil
}

// Removing an already absent directory is safe after a conflicting save.
// Only a committed removal lets the controller release the pool hold.
func (s *server) evict(ctx context.Context, v *volume, now int64, remove func(copyInfo) error) (bool, error) {
	x := &v.State
	for i, c := range x.Cache {
		if c.Node != s.node || (c.Epoch >= x.Placement.Epoch && x.Phase != "Detached") || !digest.MatchString(x.Backup) {
			continue
		}
		// Removing a pool drains clean caches without waiting for the TTL.
		if c.Until > now {
			p, err := s.get(ctx, pools, c.Pool)
			if err != nil || p.GetDeletionTimestamp() == nil {
				continue
			}
		}
		if e := s.checkRecoveryPoint(ctx, v); e != nil {
			if !c.Blocked {
				x.Cache[i].Blocked = true
				return true, s.save(ctx, v)
			}
			continue
		}
		err := remove(c)
		if err != nil && !os.IsNotExist(err) {
			log.Printf("cache cleanup %s generation %d: %v", v.Name, c.Epoch, err)
			continue
		}
		return true, s.retireCache(ctx, v, i)
	}

	return false, nil
}

func (s store) retireCache(ctx context.Context, v *volume, i int) error {
	v.State.Cache = slices.Delete(v.State.Cache, i, i+1)
	v.State.NeedsRelease = true
	return s.save(ctx, v)
}

// A label selects new allocations only. A consumer that already owns
// the path must be able to back up and drain after a label change.
func existingRoot(p *object, v *volume, c copyInfo, node string) (string, error) {
	if c.Node != node || str(p, "spec", "machine") != node || string(p.GetUID()) != c.UID || p.GetAnnotations()[pathKey(v)] != relative(v) || !slices.Contains(p.GetFinalizers(), group+"/consumer-"+v.Name) {
		return "", errors.New("pool hold missing")
	}
	if !ready(p) && p.GetDeletionTimestamp() == nil {
		return "", errors.New("pool unavailable")
	}
	root := str(p, "status", "mountPath")
	if filepath.Dir(root) != "/var/mnt" || filepath.Clean(root) != root {
		return "", errors.New("invalid mount path")
	}
	return root, nil
}

func (s store) checkRecoveryPoint(ctx context.Context, v *volume) error {
	repo, err := s.repository(ctx, v)
	if err != nil {
		return err
	}
	if err = repo.proveReadable(ctx, v.State.Backup); err != nil {
		return err
	}
	fresh, err := s.load(ctx, v.Name)
	if err != nil {
		return err
	}
	if fresh.ResourceVersion != v.ResourceVersion {
		return errors.New("volume changed during verification")
	}
	return nil
}
