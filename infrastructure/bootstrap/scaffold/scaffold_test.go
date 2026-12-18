package scaffold

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/recovery"
)

// Some tests inject an intentionally incomplete setup or simulate a race.
func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, setup func(context.Context, string, string, string) error) error {
	var adapter setupFunc
	if setup != nil {
		adapter = func(ctx context.Context, dir, name, mode string, _ bool) error { return setup(ctx, dir, name, mode) }
	}
	return run(ctx, append(args, "--operator-git"), in, out, errOut, adapter, false)
}
func RunWithWriter(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, setup setupFunc) error {
	return run(ctx, append(args, "--operator-git"), in, out, errOut, setup, true)
}

const httpsRepo = "https://git.example.org/team/lab.git"
const sshRepo = "ssh://git@git.example.org/team/lab.git"

type fixture struct {
	root, dir, remote string
	out, diagnostics  bytes.Buffer
}

// Only the test wrapper can redirect the fictional HTTPS remote to a local
// bare repository. Forbid all network transports even on a failed rewrite.
func fresh(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{root: root, dir: filepath.Join(root, "workshop"), remote: filepath.Join(root, "server.git")}
	t.Setenv("HOME", root)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test Operator")
	t.Setenv("GIT_COMMITTER_NAME", "Test Operator")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.org")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.org")
	t.Setenv("SCAFFOLD_TEST_REMOTE", f.remote)
	t.Setenv("SCAFFOLD_TEST_GIT", realGit)
	t.Setenv("SCAFFOLD_TEST_LOG", filepath.Join(root, "transport.log"))
	script := `#!/bin/sh
set -eu
case " $* " in
 *" ls-remote "*|*" push "*)
  echo "$*" >> "$SCAFFOLD_TEST_LOG"
  set -- -c "url.$SCAFFOLD_TEST_REMOTE.insteadOf=https://git.example.org/team/lab.git" "$@"
  ;;
esac
exec "$SCAFFOLD_TEST_GIT" -c protocol.allow=never -c protocol.file.allow=always "$@"
`
	if err = os.WriteFile(filepath.Join(root, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	return f
}
func (f *fixture) run(t *testing.T, answers string, setup func(context.Context, string, string, string) error, args ...string) error {
	t.Helper()
	return Run(t.Context(), args, strings.NewReader(answers), &f.out, &f.diagnostics, setup)
}
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Env = gitEnv()
	cmd.Dir = dir
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v, %s", args[0], err, b)
	}
	return strings.TrimSpace(string(b))
}
func (f *fixture) assertOffline(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(f.root, "transport.log")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected remote operation")
	}
}
func TestLocalInitCreatesDraft(t *testing.T) {
	f := fresh(t)
	if err := f.run(t, "", nil, "--non-interactive", f.dir); err != nil {
		t.Fatal(err)
	}
	f.assertOffline(t)
	if got := git(t, f.dir, "status", "--short"); got != "" {
		t.Fatal(got)
	}
	if git(t, f.dir, "branch", "--show-current") != "main" || git(t, f.dir, "rev-list", "--count", "HEAD") != "1" {
		t.Fatal("invalid initial branch or history")
	}
	files, err := intent.ReadFiles(filepath.Join(f.dir, "chomage.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := files.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if c.Cluster.Name != "workshop" || c.Layout != "files" || len(c.Machines) != 0 || c.GitOps != nil {
		t.Fatal("invalid template")
	}
	if _, err := os.Lstat(filepath.Join(f.dir, "deploy")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a local-only draft does not configure Flux")
	}
	if _, err = files.Compile(); err == nil {
		t.Fatal("an unconfigured template cannot become operational")
	}
	head := git(t, f.dir, "rev-parse", "HEAD")
	if err = f.run(t, "", nil, f.dir, "--non-interactive"); err == nil {
		t.Fatal("unexpected reinitialization")
	}
	if git(t, f.dir, "rev-parse", "HEAD") != head || git(t, f.dir, "status", "--short") != "" {
		t.Fatal("modified nonempty target")
	}
}
func TestEmptyCloneAndTypedExamples(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--bare", "-b", "master", f.remote)
	git(t, f.root, "clone", f.remote, f.dir)
	git(t, f.dir, "remote", "set-url", "origin", httpsRepo)
	if err := f.run(t, "", nil, f.dir, "--name", "test-cluster", "--repository", sshRepo, "--non-interactive"); err != nil {
		t.Fatal(err)
	}
	if git(t, f.dir, "remote", "get-url", "origin") != httpsRepo || git(t, f.dir, "branch", "--show-current") != "main" {
		t.Fatal("unexpected origin or branch")
	}
	files, err := intent.ReadFiles(filepath.Join(f.dir, "chomage.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := files.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if c.Cluster.Name != "test-cluster" || c.GitOps == nil || c.GitOps.Repository != sshRepo || !c.GitOps.SingleBranch() {
		t.Fatal("origin missing from template")
	}
	assertStarter(t, f.dir)
	for folder, name := range map[string]string{"machines": "beacon", "services": "welcome"} {
		b, err := os.ReadFile(filepath.Join(f.dir, "examples", name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		files["resources/"+folder+"/"+name+".yaml"] = b
	}
	files[intent.RootFile] = bytes.Replace(files[intent.RootFile], []byte("  # Add verified"), []byte("  trust:\n    talosCA: sha256:"+strings.Repeat("a", 64)+"\n    kubernetesCA: sha256:"+strings.Repeat("b", 64)+"\n    systemUID: 9d1c26df-b04f-4e16-adf5-5bcfaf045d1f\n  # Add verified"), 1)
	if _, err = files.Compile(); err != nil {
		t.Fatal(err)
	}
	f.assertOffline(t)
}

func TestNoPushStillConfiguresMain(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--bare", "-b", "main", f.remote)
	if err := f.run(t, "", nil, f.dir, "--repository", httpsRepo, "--non-interactive", "--no-push"); err != nil {
		t.Fatal(err)
	}
	f.assertOffline(t)
	if git(t, f.dir, "config", "--local", "branch.main.remote") != "origin" || git(t, f.dir, "config", "--local", "branch.main.merge") != "refs/heads/main" {
		t.Fatal("missing upstream")
	}
	if got := git(t, f.dir, "for-each-ref", "refs/remotes/"); got != "" {
		t.Fatal("fabricated a remote ref")
	}
	git(t, f.dir, "remote", "set-url", "origin", f.remote)
	git(t, f.dir, "-c", "push.default=simple", "-c", "push.autoSetupRemote=false", "push")
	if git(t, f.remote, "rev-parse", "main") != git(t, f.dir, "rev-parse", "HEAD") || git(t, f.dir, "rev-parse", "@{upstream}") != git(t, f.dir, "rev-parse", "HEAD") {
		t.Fatal("plain git push does not advance the configured upstream")
	}
}

func TestExplicitInitialPush(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--bare", "-b", "main", f.remote)
	if err := f.run(t, "", nil, f.dir, "--repository", httpsRepo, "--non-interactive", "--push"); err != nil {
		t.Fatal(err)
	}
	head := git(t, f.dir, "rev-parse", "HEAD")
	if head != git(t, f.remote, "rev-parse", "main") || git(t, f.dir, "rev-parse", "@{upstream}") != head {
		t.Fatal("publish verification mismatch")
	}
	if git(t, f.remote, "for-each-ref", "--format=%(refname)") != "refs/heads/main" {
		t.Fatal("unexpected published refs")
	}
	other := filepath.Join(f.root, "other")
	if err := f.run(t, "", nil, "--non-interactive", "--push", "--repository", httpsRepo, other); err == nil {
		t.Fatal("published to occupied remote")
	}
	if git(t, f.remote, "rev-parse", "main") != head {
		t.Fatal("remote history changed")
	}
	if _, err := os.Lstat(filepath.Join(other, "chomage.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created instance for occupied remote")
	}
}

func TestCompetingInitialPushPreservesBothHistories(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--bare", "-b", "main", f.remote)
	var competing string
	setup := func(ctx context.Context, dir, name, mode string) error {
		// The initial empty-remote check has succeeded. Simulate a different
		// branch appearing while the operator saves the recovery secret.
		tree := git(t, f.remote, "mktree")
		competing = git(t, f.remote, "commit-tree", tree, "-m", "Other operator")
		git(t, f.remote, "update-ref", "refs/heads/existing", competing)
		return testSetup(ctx, dir, name, mode)
	}
	err := f.run(t, "", setup, f.dir, "--repository", httpsRepo, "--non-interactive", "--recovery", "key", "--push")
	if err == nil || !strings.Contains(err.Error(), "already contains references") {
		t.Fatal("did not detect a concurrent publication")
	}
	if git(t, f.remote, "for-each-ref", "--format=%(refname)") != "refs/heads/existing" || git(t, f.remote, "rev-parse", "existing") != competing {
		t.Fatal("changed the competing remote")
	}
	if git(t, f.dir, "rev-list", "--count", "main") != "1" {
		t.Fatal("lost the local recovery commit")
	}
}

func TestPublishedCheckoutRestoresOnFreshWorkstation(t *testing.T) {
	f := fresh(t)
	first, second := filepath.Join(f.root, "operator-a"), filepath.Join(f.root, "operator-b")
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	t.Setenv("XDG_CONFIG_HOME", first)
	git(t, f.root, "init", "--bare", "-b", "main", f.remote)
	args := []string{f.dir, "--non-interactive", "--dashboard-writer", "--recovery", "key", "--repository", httpsRepo, "--push"}
	if err := RunWithWriter(t.Context(), args, strings.NewReader(""), &f.out, &f.diagnostics, profile.SetupWithWriter); err != nil {
		t.Fatal(err)
	}
	list := git(t, f.remote, "ls-tree", "-r", "--name-only", "main")
	for path := range strings.SplitSeq(list, "\n") {
		if strings.HasPrefix(path, "recovery/") && path != "recovery/instance.age" {
			if _, allowed := profile.PublicKeys()[path]; !allowed {
				t.Fatal("draft publication included a credential")
			}
		}
	}
	clone := filepath.Join(f.root, "clean")
	git(t, f.root, "clone", "--config", "core.autocrlf=true", f.remote, clone)
	assertStarter(t, clone)
	t.Setenv("XDG_CONFIG_HOME", second)
	if _, err := profile.Check(clone, true); err == nil {
		t.Fatal("restored without the master secret")
	}
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", filepath.Join(first, "chomage", ".recovery-keys", "workshop.agekey"))
	summary, err := profile.Check(clone, true)
	if err != nil {
		t.Fatal(err)
	}
	if !summary.Dashboard {
		t.Fatal("dashboard writer absent from recovery")
	}
	var readerPublic []byte
	for _, name := range []string{"sops.agekey", "ssh", "ssh.pub", "flux", "flux.pub", "dashboard-writer", "dashboard-writer.pub"} {
		expected, err := os.ReadFile(filepath.Join(first, "chomage", "workshop", name))
		if err != nil {
			t.Fatal(err)
		}
		restored, err := os.ReadFile(filepath.Join(second, "chomage", "workshop", name))
		if err != nil || len(expected) == 0 || !bytes.Equal(expected, restored) {
			t.Fatal("recovered profile does not match the initial keys")
		}
		if name == "flux.pub" {
			readerPublic = restored
		}
		if name == "dashboard-writer.pub" && bytes.Equal(readerPublic, restored) {
			t.Fatal("the dashboard must not reuse the Flux key")
		}
	}
	if git(t, clone, "status", "--short") != "" {
		t.Fatal("restoring credentials modified the checkout")
	}
}

func TestRefuseNonEmptyOrAmbiguous(t *testing.T) {
	cases := map[string]func(*testing.T, *fixture){
		"hidden-file": func(t *testing.T, f *fixture) {
			if err := os.MkdirAll(filepath.Join(f.dir, ".hidden"), 0700); err != nil {
				t.Fatal(err)
			}
		},
		"symlink": func(t *testing.T, f *fixture) {
			if err := os.Symlink(f.root, f.dir); err != nil {
				t.Fatal(err)
			}
		},
		"history": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			git(t, f.dir, "commit", "--allow-empty", "-m", "first")
		},
		"staged-file": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			path := filepath.Join(f.dir, "staged")
			if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			git(t, f.dir, "add", "staged")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
		"origin-mismatch": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			git(t, f.dir, "remote", "add", "origin", "ssh://git@git.example.org/team/other.git")
		},
		"different-push-url": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			git(t, f.dir, "remote", "add", "origin", httpsRepo)
			git(t, f.dir, "remote", "set-url", "--push", "origin", "ssh://git@git.example.org/team/other.git")
		},
		"active-merge": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			if err := os.WriteFile(filepath.Join(f.dir, ".git", "MERGE_HEAD"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			f := fresh(t)
			prepare(t, f)
			if err := f.run(t, "", nil, "--non-interactive", f.dir, "--repository", httpsRepo); err == nil {
				t.Fatal("expected blocked initialization")
			}
			f.assertOffline(t)
			if _, err := os.Stat(filepath.Join(f.dir, "chomage.yaml")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("wrote to an existing checkout")
			}
		})
	}
}
func TestNoCredentialEcho(t *testing.T) {
	f := fresh(t)
	for _, url := range []string{"https://user:DO-NOT-PRINT@git.example.org/team/lab.git", "ssh://git@git.example.org/team/lab.git?token=DO-NOT-PRINT", "ssh://DO-NOT-PRINT@git.example.org/team/lab.git", "git@git.example.org:team/../DO-NOT-PRINT.git", "file:///tmp/DO-NOT-PRINT.git"} {
		err := f.run(t, "", nil, f.dir, "--name", "lab", "--repository", url)
		if err == nil || strings.Contains(err.Error()+f.diagnostics.String()+f.out.String(), "DO-NOT-PRINT") {
			t.Fatal("leaked or accepted an unsafe URL")
		}
		f.assertOffline(t)
	}
}
func testSetup(_ context.Context, dir, name, mode string) error {
	if _, err := os.Stat(filepath.Join(dir, intent.RootFile)); err != nil {
		return err
	}
	if mode != "key" && mode != "passphrase" {
		return errors.New("bad recovery method")
	}
	if err := os.Mkdir(filepath.Join(dir, "recovery"), 0700); err != nil {
		return err
	}
	key, err := age.GenerateX25519Identity()
	if err != nil {
		return err
	}
	master, recipient, err := recovery.GenerateKey()
	if err != nil {
		return err
	}
	defer clear(master)
	bundle, err := recovery.Seal(name, map[string][]byte{"sops.agekey": []byte(key.String())}, recipient)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "recovery", "instance.age"), bundle, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "unintended"), []byte("do not stage"), 0600); err != nil {
		return err
	}
	policy := fmt.Sprintf("creation_rules:\n  - path_regex: '^secrets/.*\\.sops\\.(yaml|json)$'\n    age: '%s'\n", key.Recipient().String())
	return os.WriteFile(filepath.Join(dir, ".sops.yaml"), []byte(policy), 0600)
}
func TestInteractiveRecovery(t *testing.T) {
	f := fresh(t)
	method := ""
	setup := func(ctx context.Context, dir, name, mode string) error {
		method = mode
		return testSetup(ctx, dir, name, mode)
	}
	if err := f.run(t, "workshop\n"+httpsRepo+"\n\n\n", setup, f.dir); err != nil {
		t.Fatal(err)
	}
	f.assertOffline(t)
	if method != "passphrase" {
		t.Fatal(method)
	}
	files := git(t, f.dir, "ls-tree", "-r", "--name-only", "HEAD")
	if strings.Contains(files, "unintended") || !strings.Contains(files, "recovery/instance.age") || !strings.Contains(files, ".sops.yaml") {
		t.Fatal("unexpected recovery staging")
	}
	if !strings.Contains(files, ".gitattributes") || git(t, f.dir, "check-attr", "--cached", "text", "recovery/instance.age") != "recovery/instance.age: text: unset" {
		t.Fatal("encrypted bundles need binary Git attributes")
	}
	if !strings.Contains(f.diagnostics.String(), "Publish") {
		t.Fatal("expected explicit push question")
	}
}

func TestDashboardWriterChoice(t *testing.T) {
	for _, tt := range []struct {
		name, input string
		flags       []string
		want, ask   bool
	}{
		{"default-no", "\n\n", nil, false, true},
		{"interactive-yes", "yes\nno\n", nil, true, true},
		{"explicit-no", "", []string{"--dashboard-writer=false", "--no-push"}, false, false},
		{"batch-default", "", []string{"--non-interactive"}, false, false},
		{"batch-yes", "", []string{"--dashboard-writer", "--non-interactive"}, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fresh(t)
			args := []string{f.dir, "--name", "workshop", "--repository", httpsRepo, "--recovery", "key"}
			var called, enabled bool
			setup := func(ctx context.Context, dir, name, mode string, writer bool) error {
				called, enabled = true, writer
				return testSetup(ctx, dir, name, mode)
			}
			if err := RunWithWriter(t.Context(), append(args, tt.flags...), strings.NewReader(tt.input), &f.out, &f.diagnostics, setup); err != nil {
				t.Fatal(err)
			}
			if !called || enabled != tt.want || strings.Contains(f.diagnostics.String(), "dashboard") != tt.ask {
				t.Fatal("unexpected dashboard writer choice")
			}
			if strings.Contains(f.out.String(), "dashboard-writer.pub") != tt.want {
				t.Fatal("registration guidance must follow an explicit opt-in")
			}
			f.assertOffline(t)
		})
	}
}

func TestDashboardWriterRequiresProtectedRepository(t *testing.T) {
	f := fresh(t)
	args := []string{f.dir, "--non-interactive", "--dashboard-writer"}
	setup := func(context.Context, string, string, string, bool) error {
		t.Fatal("unapproved writer generation")
		return nil
	}
	for _, extra := range [][]string{{"--recovery", "key"}, {"--repository", httpsRepo}, {"--repository", httpsRepo, "--from", "../../../examples/chomage.yaml"}} {
		if err := RunWithWriter(t.Context(), append(args, extra...), strings.NewReader(""), &f.out, &f.diagnostics, setup); err == nil {
			t.Fatal("writer requires both a repository and recovery")
		}
	}
	if err := f.run(t, "", testSetup, append(args, "--recovery", "key", "--repository", httpsRepo)...); err == nil {
		t.Fatal("legacy setup cannot generate a writer")
	}
	if _, err := os.Lstat(f.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a target with inconsistent writer settings")
	}
	f.assertOffline(t)
}

func TestAbortBeforeCommitOnRecoveryFailure(t *testing.T) {
	for _, mode := range []string{"error", "malformed", "concurrent-edit", "redirect", "private-policy", "symlink", "unexpected-resource"} {
		t.Run(mode, func(t *testing.T) {
			f := fresh(t)
			setup := func(ctx context.Context, dir, name, choice string) error {
				if mode == "error" {
					return errors.New("DO-NOT-PRINT")
				}
				if err := testSetup(ctx, dir, name, choice); err != nil {
					return err
				}
				target, body := intent.RootFile, "DO-NOT-PRINT"
				switch mode {
				case "malformed":
					target = "recovery/instance.age"
				case "redirect":
					git(t, dir, "remote", "set-url", "origin", "ssh://git@git.example.org/team/other.git")
					return nil
				case "symlink":
					path := filepath.Join(dir, ".sops.yaml")
					if err := os.Rename(path, path+".old"); err != nil {
						return err
					}
					return os.Symlink(path+".old", path)
				case "private-policy":
					target = ".sops.yaml"
					rule, err := os.ReadFile(filepath.Join(dir, target))
					if err != nil {
						return err
					}
					body = string(rule) + "# private material DO-NOT-PRINT\n"
				case "unexpected-resource":
					target = "resources/machines/beacon.yaml"
					b, err := os.ReadFile(filepath.Join(dir, "examples/beacon.yaml"))
					if err != nil {
						return err
					}
					body = string(b)
				}
				return os.WriteFile(filepath.Join(dir, target), []byte(body), 0600)
			}
			err := f.run(t, "", setup, "--non-interactive", "--repository", httpsRepo, "--recovery", "passphrase", f.dir)
			if err == nil || strings.Contains(err.Error()+f.out.String()+f.diagnostics.String(), "DO-NOT-PRINT") {
				t.Fatal("missing or unsafe error")
			}
			if git(t, f.dir, "ls-files") != "" || git(t, f.dir, "for-each-ref") != "" {
				t.Fatal("staged or committed invalid files")
			}
			f.assertOffline(t)
		})
	}
}
func TestImportSplit(t *testing.T) {
	f := fresh(t)
	if err := f.run(t, "", nil, "--from", "../../../examples/chomage.yaml", "--repository", httpsRepo, "--non-interactive", f.dir); err != nil {
		t.Fatal(err)
	}
	c, err := intent.Load(filepath.Join(f.dir, "chomage.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Layout != "files" || c.Cluster.Name != "workshop" || len(c.Machines) != 1 || c.GitOps == nil || !c.GitOps.SingleBranch() {
		t.Fatal("lost typed resources")
	}
	assertStarter(t, f.dir)
	f.assertOffline(t)
}

func TestImportProtectsRecovery(t *testing.T) {
	for _, marker := range []string{"recovery", ".sops.yaml", "fresh-key", "rename"} {
		t.Run(marker, func(t *testing.T) {
			f := fresh(t)
			b, err := os.ReadFile("../../../examples/chomage.yaml")
			if err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(f.root, "chomage.yaml")
			if err := os.WriteFile(source, b, 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--from", source, "--non-interactive", f.dir}
			switch marker {
			case "recovery":
				err = os.Mkdir(filepath.Join(f.root, marker), 0700)
			case ".sops.yaml":
				err = os.WriteFile(filepath.Join(f.root, marker), []byte("DO-NOT-PRINT"), 0600)
			case "fresh-key":
				args = append(args, "--recovery", "key")
			case "rename":
				args = append(args, "--name", "other")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := f.run(t, "", testSetup, args...); err == nil || strings.Contains(err.Error(), "DO-NOT-PRINT") {
				t.Fatal("expected protection against loss of recovery state")
			}
			if _, err := os.Lstat(f.dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("wrote an invalid import")
			}
			f.assertOffline(t)
		})
	}
}

func TestPromptCancellationAndConflicts(t *testing.T) {
	f := fresh(t)
	for _, args := range [][]string{
		{}, {"--name", "Invalid"}, {"--name", "test", "--recovery", "bogus", "--non-interactive"},
		{"--push", "--no-push"}, {"--non-interactive", "--push"}, {"--unknown"},
		{"--name", "lab", "--recovery", "none", "--repository", httpsRepo}, {"extra"},
	} {
		if err := f.run(t, "", nil, append(args, f.dir)...); err == nil {
			t.Fatal("accepted invalid or incomplete inputs")
		}
	}
	if err := f.run(t, "", nil, "--help"); err != nil || !strings.Contains(f.out.String(), "--repository") {
		t.Fatal("help unavailable")
	}
	if _, err := os.Stat(f.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a target with incomplete inputs")
	}
	f.assertOffline(t)
}

func TestCurrentDirAndExplicitNoPush(t *testing.T) {
	for _, option := range []string{"--no-push", "--push=false"} {
		t.Run(option, func(t *testing.T) {
			f := fresh(t)
			if err := os.Mkdir(f.dir, 0700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(f.dir)
			if err := f.run(t, "", nil, "--name", "null", "--repository", httpsRepo, "--recovery", "none", option); err != nil {
				t.Fatal(err)
			}
			if f.diagnostics.Len() != 0 {
				t.Fatal("unexpected interactive question")
			}
			files, err := intent.ReadFiles(intent.RootFile)
			if err != nil {
				t.Fatal(err)
			}
			draft, err := files.Draft()
			if err != nil || draft.Cluster.Name != "null" {
				t.Fatal("valid DNS label must stay a string")
			}
			f.assertOffline(t)
		})
	}
}

func TestIgnoreForeignGitContext(t *testing.T) {
	f := fresh(t)
	foreign := filepath.Join(f.root, "foreign")
	git(t, f.root, "init", "-b", "other", foreign)
	t.Run("with-env", func(t *testing.T) {
		t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
		t.Setenv("GIT_WORK_TREE", foreign)
		t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
		if err := f.run(t, "", nil, "--non-interactive", f.dir); err != nil {
			t.Fatal(err)
		}
	})
	if git(t, foreign, "for-each-ref") != "" || git(t, foreign, "status", "--short") != "" || git(t, foreign, "branch", "--show-current") != "other" {
		t.Fatal("changed the parent checkout")
	}
	f.assertOffline(t)
}
