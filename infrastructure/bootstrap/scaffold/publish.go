package scaffold

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"io"
	"maps"
	"os"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/github"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

func (o *options) gitIdentity(p prompt) error {
	url, err := sshURL(o.repository)
	if err != nil {
		return err
	}
	host := (coreapi.GitOps{Repository: url}).Host()
	if host == "github.com" && o.hostKey == "" {
		return nil
	}
	if o.hostKey == "" {
		o.hostKey, err = p.ask("Verified SSH host public key for "+host+" (ssh-ed25519 ...)", "")
		if err != nil {
			return err
		}
	}

	key, _, opts, rest, err := ssh.ParseAuthorizedKey([]byte(o.hostKey))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || len(opts) > 0 || len(rest) > 0 {
		return errors.New("supply the verified Ed25519 host public key with --git-host-key")
	}
	o.hostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	return nil
}

func (o options) review(ctx context.Context, p prompt, out io.Writer, patch []byte, session *profile.Session) error {
	question := "Commit locally on main?"
	var details strings.Builder
	if session != nil {
		session.Hint(&details)
	}
	if o.push {
		url, err := sshURL(o.repository)
		if err != nil {
			return err
		}
		if github.Repository(url) != "" && github.Available() {
			fmt.Fprintln(&details, "\nAfter approval you can use gh to register the deploy keys. For manual setup, add git-bootstrap and git-reader before the push.")
		} else {
			fmt.Fprintln(&details, "\nRegister the public Git keys git-bootstrap and git-reader in the empty private repository before continuing.")
		}
		question = "Commit and push main to " + url + "?"
		if o.resuming {
			question = "Push main to " + url + "?"
		}
	}
	text := details.String()
	if privateMarker(patch) || privateMarker([]byte(text)) || !utf8.ValidString(text) ||
		strings.IndexFunc(text, func(r rune) bool { return r != '\n' && !unicode.IsPrint(r) }) != -1 {
		return errors.New("refusing to display unsafe Git review data")
	}
	read := func(context.Context) (string, error) { return p.read() }
	return review.Git(ctx, out, read, patch, text+"\n"+question)
}

func (o options) publish(ctx context.Context, p prompt, out io.Writer, oid string, session *profile.Session) error {
	g := gitRepo{dir: o.dir}
	url, err := sshURL(o.repository)
	if err != nil {
		return err
	}
	publisher, err := session.Publisher()
	if err != nil {
		return err
	}
	remote := gitaccess.Remote{Directory: o.dir, Profile: publisher, URL: url}
	published := false
	if o.resuming {
		// Acknowledgement may have been lost. The read-only key can also
		// be unregistered. Publish will always recheck for an empty remote.
		head, readErr := remote.Head(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if readErr == nil && head != "" {
			if head != oid {
				return errors.New("remote main differs from the initial commit, no push attempted")
			}
			published = true
		} else {
			patch, err := gitaccess.Diff(ctx, o.dir, "", oid)
			if err != nil {
				return err
			}
			if err := o.review(ctx, p, out, patch, session); err != nil {
				return err
			}
		}
	}
	if repo := github.Repository(url); !published && repo != "" && github.Available() {
		keys := session.GitPublicKeys()
		writers := "git-bootstrap"
		if _, ok := keys["git-writer"]; ok {
			writers += " and git-writer"
		}
		answer, e := p.ask("Use gh to register deploy keys on github.com/"+repo+" (git-reader read-only, "+writers+" read/write)?", "y/N")
		if e != nil {
			return e
		}
		if strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
			if err = github.Register(ctx, repo, keys); err != nil {
				return fmt.Errorf("%w. Existing keys were left in place. Check registration and run chomage init --resume from this checkout", err)
			}
			fmt.Fprintln(out, "Verified GitHub deploy keys on "+repo+".")
		}
	}
	origin, err := g.origin(ctx)
	current, e := g.read(ctx, "rev-parse", "HEAD")
	branch, branchErr := g.read(ctx, "symbolic-ref", "HEAD")
	status, statusErr := g.read(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil || e != nil || current != oid || origin != o.repository ||
		branchErr != nil || branch != "refs/heads/main" || statusErr != nil || status != "" {
		return errors.New("origin or local commit changed, publication cancelled")
	}
	if !published {
		if err = remote.Publish(ctx, "", oid); err != nil {
			return fmt.Errorf("%w. The local commit is safe. Run bootstrap init --resume after checking key registration", err)
		}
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
	oid, err := g.read(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || !objectID.MatchString(oid) {
		return errors.New("cannot establish the local main commit")
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"rev-parse", "--show-toplevel"}, dir},
		{[]string{"symbolic-ref", "HEAD"}, "refs/heads/main"},
		{[]string{"rev-list", "--count", oid}, "1"},
		{[]string{"status", "--porcelain", "--untracked-files=all"}, ""},
		{[]string{"log", "-1", "--format=%B", oid}, "Initialize Chomage instance\n"},
	} {
		val, e := g.read(ctx, test.args...)
		if e != nil || val != test.want {
			return errors.New("resume requires a clean initial main checkout")
		}
	}
	f, err := resources.ReadFiles(dir)
	if err != nil {
		return err
	}
	c, err := instance.Draft(f)
	url, e := sshURL(origin)
	if err != nil || e != nil || c.GitOps == nil || c.GitOps.Repository != url {
		return errors.New("instance does not match the Git origin")
	}
	o := options{dir: dir, repository: origin, name: c.Cluster.Name, push: true, resuming: true}
	expected, err := o.cluster()
	if err != nil {
		return err
	}
	files, err := instance.Split(expected)
	if err != nil {
		return err
	}
	ring, e := instance.Keys(f)
	if e != nil || ring == nil {
		return errors.New("missing initial keys")
	}
	if err = instance.PutKeys(files, ring); err != nil {
		return err
	}
	if !maps.EqualFunc(files, f, bytes.Equal) {
		return errors.New("resume requires the original Cluster, Registry and keys")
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
	session, err := profile.OpenDesired(ctx, dir, c)
	if err != nil {
		return err
	}
	defer session.Close()
	if !session.HasPublisher() {
		return errors.New("the initial snapshot lacks a pinned publisher and Flux reader")
	}

	if err = o.publish(ctx, prompt{reader: bufio.NewReader(in), out: errOut}, out, oid, session); err != nil {
		return err
	}
	fmt.Fprintln(out, "Verified the initial main commit on origin.")
	fmt.Fprintln(out, "After publication, run chomage create registry and select chomage to pin the first platform release.")
	return nil
}
