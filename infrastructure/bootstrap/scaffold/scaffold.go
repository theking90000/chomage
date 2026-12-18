// Package scaffold creates the initial declarative instance and its source commit.
package scaffold

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

func (o options) cluster() (intent.Config, error) {
	repo, err := sshURL(o.repository)
	if err != nil {
		return intent.Config{}, err
	}
	c := intent.Config{Schema: intent.Schema, Layout: "files", Cluster: intent.Cluster{Name: o.name, Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2"}}
	if repo != "" {
		c.GitOps = &intent.GitOps{Repository: repo, Branch: "main", SyncNamespace: intent.DefaultSync, WorkloadNamespace: intent.DefaultWorkloads}
	}
	return c, nil
}

func destination(dir string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() {
		return false, errors.New("target must be a real directory, not a file or symlink")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, errors.New("cannot read the target directory")
	}
	if len(entries) == 0 {
		return false, nil
	}
	if len(entries) != 1 || entries[0].Name() != ".git" || !entries[0].IsDir() {
		return false, errors.New("refusing to overwrite an existing checkout, choose an empty directory or a new empty clone")
	}
	return true, nil
}

func createFiles(root *os.Root, files map[string][]byte) error {
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if err := root.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return errors.New("cannot prepare the instance directories")
		}
		f, err := root.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errors.New("cannot create an instance file exclusively, inspect the target")
		}
		_, writeErr := f.Write(files[p])
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			return errors.New("writing an instance file failed, inspect the target")
		}
	}
	return nil
}

// readBounded refuses special files, symlinks, replaced files and size changes.
func readBounded(root *os.Root, path string) ([]byte, error) {
	const limit = intent.MaxResourceFile
	bad := errors.New("expected an ordinary, bounded generated file")
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, bad
	}
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, bad
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !os.SameFile(info, after) {
		return nil, bad
	}
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, bad
	}
	return b, nil
}

func privateMarker(b []byte) bool {
	return bytes.Contains(b, []byte("AGE-SECRET-KEY-")) || bytes.Contains(b, []byte("PRIVATE KEY"))
}

// Initialize prepares the repository locally. The first remote write happens
// only after a complete encrypted commit and explicit publication consent.
func Initialize(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 1 && args[0] == "--resume" {
		return resume(ctx, in, out, errOut)
	}
	o, err := parseOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = io.WriteString(out, usage)
		return err
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	cloned, err := destination(o.dir)
	if err != nil {
		return err
	}
	g := gitRepo{dir: o.dir}
	var origin string
	if cloned {
		origin, err = g.inspectEmpty(ctx)
		if err != nil {
			return err
		}
	}
	questions := prompt{scanner: bufio.NewScanner(in), out: errOut}
	if err = o.complete(questions, origin); err != nil {
		return err
	}
	if err = o.gitIdentity(questions); err != nil {
		return err
	}
	c, err := o.cluster()
	if err != nil {
		return err
	}
	files, err := intent.Split(c)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.MkdirAll(o.dir, 0700); err != nil {
		return errors.New("cannot create the target directory")
	}
	root, err := os.OpenRoot(o.dir)
	if err != nil {
		return errors.New("cannot open the target directory")
	}
	defer root.Close()
	lock, err := root.Open(".")
	if err != nil {
		return errors.New("cannot lock the target directory")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("another initializer owns this directory")
	}
	if current, err := destination(o.dir); err != nil || current != cloned {
		return errors.New("target changed during initialization")
	}
	var session *profile.Session
	if o.recovery != "none" {
		var ring intent.Keyring
		session, ring, err = profile.New(ctx, o.dir, c, o.recovery, profile.InitialKeys{Publisher: o.managed(), Dashboard: o.writer, HostKey: o.hostKey})
		if err != nil {
			return err
		}
		defer session.Close()
		if err = files.Put("Keyring", o.name, intent.KeysFile, ring); err != nil {
			return err
		}
	}
	if _, err = files.Draft(); err != nil {
		return err
	}
	if err = g.prepare(ctx, cloned, origin, o.repository, o.push && !o.managed()); err != nil {
		return err
	}
	if err = createFiles(root, files); err != nil {
		return err
	}
	actual, err := intent.ReadFiles(o.dir)
	if err != nil || !maps.EqualFunc(files, actual, bytes.Equal) {
		return errors.New("instance changed before the initial commit")
	}
	for _, data := range files {
		if privateMarker(data) {
			return errors.New("refusing to commit plaintext credentials")
		}
	}
	oid, err := g.commit(ctx, o.repository, files)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Created the %s instance on local main.\n", o.name)
	fmt.Fprintln(out, "Resources are identified by kind and metadata.name. Any .yaml file can contain multiple documents separated by ---.")
	if session != nil {
		session.Hint(out, o.recovery)
	}
	if o.push {
		if o.managed() {
			if err = o.publish(ctx, questions, out, oid, session); err != nil {
				return err
			}
		} else if err = g.publish(ctx, o.repository, oid); err != nil {
			return err
		}
		fmt.Fprintln(out, "Verified the initial main commit on origin.")
	} else if o.managed() {
		fmt.Fprintln(out, "After adding the Git public keys, run bootstrap init --resume from this checkout to publish.")
	}
	if o.recovery == "none" {
		fmt.Fprintln(out, "Recovery is not configured.")
	}
	return nil
}
