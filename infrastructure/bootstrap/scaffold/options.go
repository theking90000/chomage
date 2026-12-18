package scaffold

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
)

const usage = `Usage
  bootstrap init [directory] [options]
  bootstrap init --split

Initialize an empty directory or an empty Git clone and create a local main commit.
By default there is no remote write. Use an existing empty private repository for --push.

  --name NAME          cluster DNS label (defaults to the directory name)
  --repository URL     ssh://git@host/group/repo.git or https://host/group/repo.git
  --recovery MODE      key, passphrase or none
  --dashboard-writer   generate a separate dashboard SSH key and seal it for recovery
  --push               publish the new main branch after verifying an empty remote
  --no-push            skip the publication prompt and stay local
  --non-interactive    skip prompts (defaults to no recovery setup and no push)
  --from FILE          convert validated public configuration only, without recovery

Use --split alone inside an existing instance to convert its inline inventory in
place. Review and commit the resulting files together.
`

type options struct {
	dir, name, repository, recovery, from string
	push, noPush, batch                   bool
	writer, writerSet                     bool
}

func parseOptions(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.name, "name", "", "")
	fs.StringVar(&o.repository, "repository", "", "")
	fs.StringVar(&o.recovery, "recovery", "", "")
	fs.StringVar(&o.from, "from", "", "")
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
		if f.Name == "dashboard-writer" {
			o.writerSet = true
		}
	})
	if o.from != "" {
		if o.recovery != "" && o.recovery != "none" {
			return o, errors.New("--from only converts public configuration, preserve the original credentials separately")
		}
		o.recovery = "none"
	}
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
var repositoryURL = regexp.MustCompile(`^(ssh://git@|https://)([a-z0-9][a-z0-9.-]*[a-z0-9](/[a-zA-Z0-9_-]+)+/[a-zA-Z0-9_.-]+\.git)$`)

func sshURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	m := repositoryURL.FindStringSubmatch(raw)
	if len(m) < 3 || len(raw) > 1024 || strings.Contains(raw, "..") {
		return "", errors.New("expected a credential-free ssh://git@host/group/repo.git or https://host/group/repo.git URL")
	}
	return "ssh://git@" + m[2], nil
}

type prompt struct {
	scanner *bufio.Scanner
	out     io.Writer
}

func (p prompt) ask(label, def string) (string, error) {
	if _, err := fmt.Fprintf(p.out, "%s [%s] ", label, def); err != nil {
		return "", errors.New("cannot display init prompt")
	}
	if !p.scanner.Scan() {
		return "", errors.New("initialization cancelled, provide all requested answers or use --non-interactive")
	}
	value := strings.TrimSpace(p.scanner.Text())
	if value == "" {
		return def, nil
	}
	return value, nil
}

func (p prompt) confirm(label string) (bool, error) {
	choice, err := p.ask(label+" (yes/no)", "no")
	if err != nil {
		return false, err
	}
	switch strings.ToLower(choice) {
	case "yes", "y":
		return true, nil
	case "no", "n":
		return false, nil
	default:
		return false, errors.New("expected yes or no")
	}
}

func (o *options) complete(p prompt, origin string, source *intent.Config) error {
	if source != nil {
		if o.name != "" && o.name != source.Cluster.Name {
			return errors.New("cannot rename an imported cluster")
		}
		o.name = source.Cluster.Name
	}
	if o.name == "" {
		def := strings.ToLower(filepath.Base(o.dir))
		if !intent.Name(def) {
			def = ""
		}
		o.name = def
		if !o.batch {
			value, err := p.ask("Cluster name", def)
			if err != nil {
				return err
			}
			o.name = value
		}
	}
	if !intent.Name(o.name) {
		return errors.New("provide a valid short lowercase DNS label with --name")
	}
	if o.repository == "" {
		o.repository = origin
	}
	if o.repository == "" && source != nil && source.GitOps != nil {
		o.repository = source.GitOps.Repository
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
	if source != nil && source.GitOps != nil && source.GitOps.Repository != dest {
		return errors.New("imported GitOps destination differs from the intended repository")
	}
	if o.recovery == "" {
		o.recovery = "none"
		if !o.batch {
			mode, err := p.ask("Recovery method (key, passphrase, none)", "key")
			if err != nil {
				return err
			}
			o.recovery = mode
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
	if !o.writerSet && !o.batch && dest != "" && o.recovery != "none" {
		o.writer, err = p.confirm("Generate a separate dashboard SSH key for web edits and include it in encrypted recovery? Registration is manual.")
		if err != nil {
			return err
		}
	}
	if !o.push && !o.noPush && !o.batch && dest != "" {
		o.push, err = p.confirm("Publish the first commit to " + dest + " on main?")
		if err != nil {
			return err
		}
	}
	return nil
}
