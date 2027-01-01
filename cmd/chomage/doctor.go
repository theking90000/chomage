package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"golang.org/x/term"

	"github.com/theking90000/chomage/packages/git/editor"
)

func doctor(in io.Reader, out io.Writer) error {
	w := wizard{in: bufio.NewReader(in), out: out}
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		w.tty = f
	}
	w.section("Git health")
	version, err := git(nil, "--version")
	if err != nil {
		return err
	}
	fmt.Fprintln(out, version)
	if err := gitIdentity(); err != nil {
		fmt.Fprintln(out, "!", err)
	} else {
		fmt.Fprintln(out, "✓ Git identity configured")
	}
	if _, err := exec.LookPath("gh"); err != nil {
		fmt.Fprintln(out, "GitHub CLI unavailable (optional)")
	} else if user, err := gh("api", "user", "--jq", ".login"); err == nil {
		fmt.Fprintln(out, "✓ GitHub account", user)
	} else {
		fmt.Fprintln(out, "! Check gh auth status --hostname github.com")
	}
	head, err := cleanHead()
	if err != nil {
		return err
	}
	branch := currentBranch()
	fmt.Fprintf(out, "✓ Clean tracked files on %s at %s\n", branch, head[:8])
	name, remote, err := localRemote()
	if err != nil {
		fmt.Fprintln(out, "!", err)
	} else if name == "" {
		fmt.Fprintln(out, "! No remote configured")
	} else {
		fmt.Fprintln(out, name, remote)
		if !pushMatches(name, remote) {
			fmt.Fprintln(out, "! Check push destination")
		}
		if ok, err := published(name, branch, head); err != nil {
			fmt.Fprintln(out, "!", err)
		} else if ok {
			fmt.Fprintln(out, "✓ Branch published")
		} else {
			fmt.Fprintln(out, "! Remote branch missing or differs from HEAD")
		}
		if repo := githubRepo(remote); repo != "" {
			if v, err := visibility(repo); err == nil {
				fmt.Fprintln(out, "GitHub visibility", v)
			} else {
				fmt.Fprintln(out, "! Cannot verify repository visibility")
			}
		}
	}
	w.Session, err = editor.Open(".", head)
	if err != nil {
		return err
	}
	cluster, err := w.cluster()
	if err != nil {
		return err
	}
	if cluster == "" {
		fmt.Fprintln(out, "Run chomage init to set up a cluster.")
		return nil
	}
	var failures []error
	if err := w.checkStorageClassNames(); err != nil {
		failures = append(failures, err)
	}
	if err := w.checkStoragePools(); err != nil {
		failures = append(failures, err)
	}
	for _, name := range integrationNames() {
		if err := integrations[name].Doctor(&w); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

// All three declarations publish into the same Kubernetes StorageClass namespace.
// Keep this cross-application check in doctor so editing one offer stays independent.
func (w *wizard) checkStorageClassNames() error {
	all, err := w.List()
	if err != nil {
		return err
	}
	owners := map[string]string{}
	var conflicts []error
	for _, item := range all {
		key := item.ID()
		switch key {
		case id("storage", "LocalStorageClass", key.Name), id("storage", "RemoteStorageClass", key.Name), id("storage", "PortableStorageClass", key.Name):
			if previous := owners[key.Name]; previous != "" {
				conflicts = append(conflicts, fmt.Errorf("StorageClass/%s is declared by both %s and %s", key.Name, previous, key.Kind))
			} else {
				owners[key.Name] = key.Kind
			}
		}
	}
	return errors.Join(conflicts...)
}
