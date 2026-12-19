package scaffold

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
)

const usage = `Usage
  chomage init [directory] [options]
  chomage init --resume

Initialize an empty directory or an empty Git clone and create a local main commit.
Review the exact Git diff before committing. Managed instances with a remote
offer to publish to the empty private repository in the same review.
Set CHOMAGE_PASSPHRASE to supply the master passphrase without typing it.

  --name NAME          cluster DNS label (defaults to the directory name)
  --repository URL     SSH clone URL, git@host:path or corresponding HTTPS URL
  --git-host-key KEY   verified public ssh-ed25519 host key, required for custom servers
  --operator-git       use preconfigured operator Git credentials for the initial push
  --recovery MODE      passphrase (default), key or none
  --dashboard-writer   generate a separate dashboard SSH key and seal it for recovery
  --push               publish the new main branch after verifying an empty remote
  --no-push            review and commit locally without publishing
  --non-interactive    skip prompts (defaults to no push, no recovery unless supplied)
`

type options struct {
	dir, name, repository, recovery string
	hostKey                         string
	operatorGit                     bool
	push, noPush, batch, resuming   bool
	writer                          bool
}

func parseOptions(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.name, "name", "", "")
	fs.StringVar(&o.repository, "repository", "", "")
	fs.StringVar(&o.hostKey, "git-host-key", "", "")
	fs.BoolVar(&o.operatorGit, "operator-git", false, "")
	fs.StringVar(&o.recovery, "recovery", "", "")
	fs.BoolVar(&o.push, "push", false, "")
	fs.BoolVar(&o.writer, "dashboard-writer", false, "")
	fs.BoolVar(&o.noPush, "no-push", false, "")
	fs.BoolVar(&o.batch, "non-interactive", false, "")
	// Permit a single target directory before or after options.
	var targets []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, flag.ErrHelp
			}
			return o, errors.New("invalid init options, see bootstrap init --help")
		}
		args = fs.Args()
		if len(args) > 0 {
			targets = append(targets, args[0])
			args = args[1:]
		}
	}
	if len(targets) > 1 || o.push && o.noPush {
		return o, errors.New("expected at most one directory and one publication choice")
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "push" && !o.push {
			o.noPush = true
		}
	})
	target := "."
	if len(targets) == 1 {
		target = targets[0]
	}
	if target == "" || strings.Contains(target, "://") || strings.ContainsAny(target, "\x00\n\r") {
		return o, errors.New("invalid destination directory")
	}
	dir, err := filepath.Abs(target)
	if err != nil || slices.Contains(strings.Split(dir, string(filepath.Separator)), ".git") {
		return o, errors.New("invalid destination directory")
	}
	o.dir = dir
	return o, nil
}

// The instance stores the repository URL. Reject credentials, query strings,
// paths to local repositories and URL fragments.
func sshURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	return intent.SSHRepository(raw)
}

type prompt struct {
	reader *bufio.Reader
	out    io.Writer
}

// Never treat an unterminated answer at EOF as consent.
func (p prompt) read() (string, error) {
	line, err := p.reader.ReadSlice('\n')
	if err != nil {
		return "", review.ErrDeclined
	}
	return strings.TrimSpace(string(line)), nil
}

func (p prompt) ask(label, def string) (string, error) {
	if _, err := fmt.Fprintf(p.out, "%s [%s] ", label, def); err != nil {
		return "", errors.New("cannot display init prompt")
	}
	value, err := p.read()
	if err != nil {
		return "", err
	}
	if value == "" {
		return def, nil
	}
	return value, nil
}

func (o *options) complete(p prompt, origin string) error {
	if o.name == "" {
		o.name = strings.ToLower(filepath.Base(o.dir))
	}
	if !intent.Name(o.name) {
		return errors.New("provide a valid short lowercase DNS label with --name")
	}
	if o.repository == "" {
		o.repository = origin
	}
	if o.repository == "" && !o.batch {
		raw, err := p.ask("Private Git repository URL, leave blank for local use", "")
		if err != nil {
			return err
		}
		o.repository = raw
	}
	dest, err := sshURL(o.repository)
	if err != nil {
		return err
	}
	if origin != "" {
		existing, err := sshURL(origin)
		if err != nil || dest != existing {
			return errors.New("requested repository does not match the clone origin")
		}
		o.repository = origin
	}
	if o.recovery == "" {
		o.recovery = "none"
		if !o.batch || os.Getenv("CHOMAGE_PASSPHRASE") != "" || os.Getenv("CHOMAGE_PASSPHRASE_FD") != "" {
			o.recovery = "passphrase"
		}
	}
	switch o.recovery {
	case "key", "passphrase", "none":
	default:
		return errors.New("choose --recovery key, passphrase or none")
	}
	if o.push && dest == "" {
		return errors.New("--push requires a private repository URL or a clone with origin")
	}
	if o.writer && (dest == "" || o.recovery == "none") {
		return errors.New("--dashboard-writer requires a Git repository and key or passphrase recovery")
	}
	if !o.noPush && !o.batch && o.managed() {
		o.push = true
	}
	return nil
}
