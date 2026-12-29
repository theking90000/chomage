package main

import (
	"bufio"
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
	pkg, err := w.Get(id("packages", "Package", "chomage-operator"))
	if err != nil {
		fmt.Fprintln(out, "Run chomage operator add to configure the operator.")
		return nil
	}
	sync, err := w.Get(id("git", "GitSync", cluster+"-sync"))
	if err != nil {
		fmt.Fprintln(out, "Run chomage git sync to configure GitSync.")
		return nil
	}
	fields := sync.Spec()
	if fields["url"] != remote || fields["branch"] != branch {
		fmt.Fprintln(out, "! GitSync differs from local branch or remote")
	}
	fmt.Fprintln(out, "Operator and GitSync declared. Cluster installation not checked.")
	if w.tty == nil || !w.yes("Unlock credentials to verify the deploy key and SSH host entry?", false) {
		return nil
	}
	if err = w.unlock(); err != nil {
		return err
	}
	if err = w.loadSync(cluster, pkg.Spec()); err != nil {
		return err
	}
	p := w.syncPlan
	fmt.Fprintln(out, "✓ Deploy credential readable and SSH host entry present")
	if repo := githubRepo(p.url); repo != "" {
		return w.register(repo, p)
	}
	return nil
}
