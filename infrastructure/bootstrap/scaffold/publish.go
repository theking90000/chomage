package scaffold

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

func (o options) managed() bool {
	return o.repository != "" && o.recovery != "none" && !o.operatorGit
}

func (o *options) gitIdentity(p prompt) error {
	if o.repository == "" || o.recovery == "none" {
		if o.hostKey != "" {
			return errors.New("Git host keys require a protected Git instance")
		}
		return nil
	}
	url, err := sshURL(o.repository)
	if err != nil {
		return err
	}
	host := (intent.GitOps{Repository: url}).Host()
	if host == "github.com" && o.hostKey == "" {
		return nil
	}
	if o.hostKey == "" && o.managed() && !o.batch {
		o.hostKey, err = p.ask("Verified SSH host public key for "+host+" (ssh-ed25519 ...)", "")
		if err != nil {
			return err
		}
	}
	if o.hostKey == "" && !o.managed() {
		return nil
	}
	key, _, opts, rest, err := ssh.ParseAuthorizedKey([]byte(o.hostKey))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || len(opts) > 0 || len(rest) > 0 {
		return errors.New("supply the verified Ed25519 host public key with --git-host-key")
	}
	o.hostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	return nil
}

func (o options) publish(ctx context.Context, p prompt, out io.Writer, oid string, session *profile.Session) error {
	g := gitRepo{dir: o.dir}
	url, err := sshURL(o.repository)
	if err != nil {
		return err
	}
	dir, err := session.Publication()
	if err != nil {
		return err
	}
	remote := gitaccess.Remote{Directory: o.dir, Profile: dir, URL: url}
	if !o.batch {
		fmt.Fprintln(out, "\nAdd the Git keys above to", url)
		fmt.Fprintln(out, "Only public keys belong on the Git host. Verify this is an empty private repository.")
		proceed, err := p.confirm("Verify access and publish main now?")
		if err != nil || !proceed {
			return errors.New("initial commit saved locally, run bootstrap init --resume from this checkout when ready")
		}
	}
	origin, err := g.origin(ctx)
	current, e := g.read(ctx, "rev-parse", "HEAD")
	if err != nil || e != nil || current != oid || origin != o.repository {
		return errors.New("origin or local commit changed, publication cancelled")
	}
	if err = remote.Publish(ctx, "", oid, o.writer); err != nil {
		return fmt.Errorf("%w. The local commit is safe. Run bootstrap init --resume after checking key registration", err)
	}
	// Git may update the tracking ref when the pinned SSH URL also
	// names origin. Accept only the verified commit or an absent ref.
	const tracking = "refs/remotes/origin/main"
	if _, err = g.read(ctx, "update-ref", tracking, oid, ""); err != nil {
		if got, e := g.read(ctx, "rev-parse", "--verify", tracking); e != nil || got != oid {
			return errors.New("main published but the remote-tracking ref differs, inspect it before proceeding")
		}
	}
	if _, err = g.read(ctx, "branch", "--set-upstream-to=origin/main", "main"); err != nil {
		return errors.New("main published, local upstream setup incomplete")
	}
	return nil
}

// resume accepts exactly an unchanged, unpublished initial tree. It never
// regenerates credentials or publishes a working history after an interruption.
func resume(ctx context.Context, in io.Reader, out, errOut io.Writer) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	guard, err := root.Open(".")
	if err != nil {
		return err
	}
	defer guard.Close()
	if syscall.Flock(int(guard.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("another operation owns this checkout")
	}
	g := gitRepo{dir: dir}
	origin, err := g.origin(ctx)
	if err != nil || origin == "" {
		return errors.New("expected the original private Git origin")
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"rev-parse", "--show-toplevel"}, dir},
		{[]string{"symbolic-ref", "HEAD"}, "refs/heads/main"},
		{[]string{"rev-list", "--count", "HEAD"}, "1"},
		{[]string{"status", "--porcelain", "--untracked-files=all"}, ""},
		{[]string{"log", "-1", "--format=%B", "HEAD"}, "Initialize Chomage instance\n"},
	} {
		val, e := g.read(ctx, test.args...)
		if e != nil || val != test.want {
			return errors.New("resume requires a clean initial main checkout")
		}
	}
	oid, err := g.read(ctx, "rev-parse", "HEAD")
	if err != nil || !objectID.MatchString(oid) {
		return errors.New("cannot establish the local main commit")
	}
	f, err := intent.ReadFiles(dir)
	if err != nil {
		return err
	}
	c, err := f.Draft()
	url, e := sshURL(origin)
	if err != nil || e != nil || c.GitOps == nil || c.GitOps.Repository != url {
		return errors.New("instance does not match the Git origin")
	}
	o := options{dir: dir, repository: origin, name: c.Cluster.Name}
	if c.Cluster.Trust != (intent.Trust{}) || len(c.Machines) != 0 || len(c.Applications) != 0 || len(c.Retired) != 0 || len(f) != 2 {
		return errors.New("resume requires the original two-resource instance")
	}
	expected, err := o.cluster()
	if err != nil {
		return err
	}
	files, err := intent.Split(expected)
	if err != nil || !bytes.Equal(files[intent.RootFile], f[intent.RootFile]) {
		return errors.New("unexpected initial Cluster")
	}
	ring, e := f.Keyring(o.name)
	if e != nil || ring == nil {
		return errors.New("missing initial Keyring")
	}
	if err = files.Put("Keyring", o.name, intent.KeysFile, *ring); err != nil {
		return err
	}
	listing, err := g.read(ctx, "ls-tree", "-r", "--name-only", oid)
	if err != nil || len(strings.Split(listing, "\n")) != len(files) {
		return errors.New("unexpected files in the initial tree")
	}
	for path, b := range files {
		id, e := g.run(ctx, b, "hash-object", "--stdin")
		entry, err := g.read(ctx, "ls-tree", oid, "--", path)
		if e != nil || err != nil || entry != "100644 blob "+id+"\t"+path {
			return errors.New("initial commit differs from the template, inspect it before publishing")
		}
		data, err := readBounded(root, path)
		if err != nil || !bytes.Equal(data, b) {
			return errors.New("unexpected local change")
		}
	}
	session, err := profile.Open(dir, c)
	if err != nil {
		return err
	}
	defer session.Close()
	if !session.HasPublisher() {
		return errors.New("the initial snapshot lacks a pinned publisher and Flux reader")
	}
	o.writer = ring.PublicKeys["dashboard"] != ""
	session.Hint(out, "")
	if err = o.publish(ctx, prompt{scanner: bufio.NewScanner(in), out: errOut}, out, oid, session); err != nil {
		return err
	}
	fmt.Fprintln(out, "Verified the initial main commit on origin.")
	return nil
}
