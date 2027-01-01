// Command chomage prepares one infrastructure repository per cluster.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/theking90000/chomage/packages/git/editor"
)

const usage = `chomage · Manage one cluster in a local Git repository

  chomage export wireguard  Export one member (defaults to Cluster.accessFrom)
  chomage export kubeconfig  Issue a Kubernetes admin certificate (default 7d)
  chomage export talosconfig Issue a Talos admin certificate (default 7d)

  chomage init              Start a repository and configure the cluster
  chomage identity create   Generate a separate passphrase-protected identity
  chomage credential add    Encrypt a file and optionally share it with the cluster
  chomage storage class add Declare a local StorageClass for a StoragePool
  chomage storage remote add  Connect an rclone Credential
  chomage storage remote-class add  Publish a remote StorageClass
  chomage storage pool add  Use system storage or an existing partition on a machine
  chomage machine add       Declare a control plane or worker in Git
  chomage add <name>        Configure an integration
  chomage operator add      Alias for chomage add operator
  chomage git sync          Set up or repair read-only Flux access
  chomage doctor            Check Git, GitHub and declared integrations

Run from the repository root. Each confirmed change is committed locally.
Interactive setup can use gh and offer to push after review.
With piped input, register keys and push separately.`

func main() {
	if err := runCLI(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "chomage:", err)
		os.Exit(1)
	}
}

func runCLI(args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && args[0] == "export" {
		return exportConfig(args[1:], out)
	}
	return run(strings.Join(args, " "), in, out)
}

func git(input []byte, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(e.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func cleanHead() (string, error) {
	prefix, err := git(nil, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	if prefix != "" {
		return "", errors.New("run from the repository root")
	}
	status, err := git(nil, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", errors.New("commit or stash existing changes first")
	}
	return git(nil, "rev-parse", "--verify", "HEAD")
}

func initialize() error {
	if _, err := os.Lstat(".git"); os.IsNotExist(err) {
		if _, err = git(nil, "rev-parse", "--git-dir"); err == nil {
			return errors.New("choose a directory outside an existing repository")
		}
		if _, err = git(nil, "init", "-b", "main"); err != nil {
			return err
		}
	}
	if _, err := git(nil, "rev-parse", "--verify", "HEAD"); err == nil {
		return nil
	}
	// Even the first editor session needs a real commit to read.
	_, err := git(nil, "commit", "--only", "--allow-empty", "-m", "Initialize Chomage repository")
	return err
}

func run(action string, in io.Reader, out io.Writer) error {
	var w wizard
	return w.run(action, in, out)
}

func (w *wizard) run(action string, in io.Reader, out io.Writer) error {
	if action == "operator add" {
		action = "add operator"
	}
	name, adding := strings.CutPrefix(action, "add ")
	app := integrations[name]
	switch action {
	case "", "help", "--help", "-h":
		fmt.Fprintln(out, usage)
		fmt.Fprintln(out, "Supported integrations:", strings.Join(integrationNames(), ", "))
		return nil
	case "doctor":
		return doctor(in, out)
	case "init", "identity create", "credential add", "machine add", "storage pool add", "storage class add", "storage remote add", "storage remote-class add":
		if err := gitIdentity(); err != nil {
			return err
		}
		if action == "init" {
			if err := initialize(); err != nil {
				return err
			}
		}
	case "git sync":
	default:
		if !adding {
			return errors.New(usage)
		}
		if app.Add == nil {
			return fmt.Errorf("unknown integration %q, choose from %s", name, strings.Join(integrationNames(), ", "))
		}
	}
	head, err := cleanHead()
	if err != nil {
		return err
	}
	session, err := editor.Open(".", head)
	if err != nil {
		return err
	}
	w.Session, w.in, w.out = session, bufio.NewReader(in), out
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		w.tty = f
	}
	w.section("Chomage  /  " + action)
	switch action {
	case "init":
		err = w.setup()
	case "identity create":
		err = w.identity()
	case "storage remote add":
		err = w.addRcloneRemote()
	case "storage remote-class add":
		err = w.addRemoteClass()
	case "storage class add":
		err = w.addLocalStorageClass()
	case "storage pool add":
		err = w.addStoragePool()
	default:
		if !adding || app.NeedsIdentity {
			if err = w.unlock(); err != nil {
				return err
			}
		}
		switch action {
		case "machine add":
			err = w.machine(false)
		case "git sync":
			err = w.operator(true)
		case "credential add":
			name := w.ask("Credential name", "")
			data, readErr := w.file("File to encrypt")
			if readErr != nil {
				return readErr
			}
			err = w.addCredential(name, data)
		default:
			err = app.Add(w)
		}
	}
	if w.err != nil {
		return w.err
	}
	if err != nil {
		return err
	}
	patch, err := session.ToDiff()
	if err != nil {
		return err
	}
	if len(patch) == 0 {
		if w.syncPlan != nil {
			return w.finish(head)
		}
		if adding {
			return nil
		}
		return errors.New("nothing changed")
	}
	if err := gitIdentity(); err != nil {
		return err
	}
	w.section("Review  /  local commit")
	for _, id := range w.changed {
		fmt.Fprintf(out, "  •  %s/%s\n", id.Kind, id.Name)
	}
	for _, key := range slices.SortedFunc(maps.Keys(w.updates), func(a, b editor.ID) int { return strings.Compare(a.Name, b.Name) }) {
		fmt.Fprintf(out, "  •  Package/%s → policy %s\n", key.Name, w.updates[key])
	}
	if !w.yes("Commit these declarations?", true) {
		if w.err != nil {
			return w.err
		}
		fmt.Fprintln(out, "Cancelled. No declarations written.")
		return nil
	}
	now, err := cleanHead()
	if err != nil {
		return err
	}
	if now != head {
		return errors.New("HEAD changed during setup, start again")
	}
	subject := w.changed[len(w.changed)-1].Name
	if action == "init" {
		subject, err = w.cluster()
		if err != nil {
			return err
		}
	}
	if len(w.updates) > 0 {
		patch, err = policyPatch(head, patch, w.updates)
		if err != nil {
			return err
		}
	}
	if _, err = git(patch, "apply", "--index", "-"); err != nil {
		return err
	}
	if _, err = git(nil, "commit", "-m", "chomage "+action+": "+subject); err != nil {
		return fmt.Errorf("%w (changes remain staged)", err)
	}
	commit, err := cleanHead()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "✓ Committed locally (%s). Review with git show --stat.\n", commit[:8])
	return w.finish(commit)
}
