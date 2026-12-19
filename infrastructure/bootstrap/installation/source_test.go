package installation

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func hostKey(t *testing.T) string {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	key, err := ssh.NewPublicKey(pub)
	must(t, err)
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func offeredHost(t *testing.T, address string, port uint16, line string) hostProbe {
	t.Helper()
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	must(t, err)
	return func(ctx context.Context, ip string, p uint16) (string, error) {
		if ip != address || p != port {
			t.Fatal("wrong SSH probe endpoint")
		}
		return ssh.FingerprintSHA256(key), ctx.Err()
	}
}

func machine(t *testing.T) intent.Machine {
	c, err := intent.Load("../../../examples/chomage.yaml")
	must(t, err)
	m := c.Machines["beacon"]
	m.Hostname = "beacon"
	m.Provisioning = &intent.Provisioning{User: "debian", Port: 22, HostKey: hostKey(t), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	return m
}

type upstreamStub struct {
	head   string
	writes int
	fail   bool
	after  func()
}

func (r *upstreamStub) Head(context.Context) (string, error) { return r.head, nil }
func (r *upstreamStub) Publish(_ context.Context, before, after string, checkDashboard bool) error {
	if r.head != before || checkDashboard || before == after {
		return errRevision
	}
	r.writes++
	if r.fail {
		return errors.New("publication interrupted")
	}
	r.head = after
	if r.after != nil {
		r.after()
	}
	return nil
}

func fixture(t *testing.T) (intent.Config, *profile.Session, *Source, *upstreamStub) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := intent.Config{Machines: map[string]intent.Machine{},
		Cluster: intent.Cluster{Name: "synthetic", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2"},
		GitOps:  &intent.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", SyncNamespace: intent.DefaultSync, WorkloadNamespace: intent.DefaultWorkloads, Branch: "main"}}
	s, k, err := profile.New(t.Context(), dir, c, "key", profile.InitialKeys{Publisher: true})
	must(t, err)
	t.Cleanup(s.Close)
	docs := intent.Files{}
	must(t, docs.PutKeys(k))
	ring := docs[intent.KeysFile]
	cluster, err := intent.Encode(intent.NewResource("Cluster", c.Cluster.Name, c.ClusterResource()))
	must(t, err)
	// The preferred machine filename is already a multi-document stream.
	must(t, os.WriteFile(filepath.Join(dir, "beacon.yaml"), bytes.Join([][]byte{ring, cluster}, []byte("---\n")), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("notes\n"), 0600))
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Setup", "-c", "user.email=test@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(gitaccess.Environment(os.Environ()), "GIT_ALLOW_PROTOCOL=")
		must(t, cmd.Run())
	}
	git("init", "--template=", "-b", "main")
	git("remote", "add", "origin", c.GitOps.Repository)
	git("add", "--", "beacon.yaml", "README.md")
	git("commit", "-m", "Initial resources")
	repo, err := gitaccess.OpenCheckout(t.Context(), dir, c)
	must(t, err)
	remote := &upstreamStub{head: repo.Revision()}
	return c, s, &Source{Desired: c, checkout: repo, head: remote.Head}, remote
}

func answers(values ...string) terminal {
	return terminal{out: io.Discard, line: func(context.Context) (string, error) {
		if len(values) == 0 {
			return "", io.EOF
		}
		first := values[0]
		values = values[1:]
		return first, nil
	}}
}

func TestReviewedMachineAndCleanRerun(t *testing.T) {
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	ctx := t.Context()
	_, initial, s, remote := fixture(t)
	initial.Close()
	root := s.checkout.Directory()
	// A resource supplied by hand, in a location never chosen by the CLI.
	path := filepath.Join(root, declaredPath)
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, declaration(t, ""), 0600))
	var published intent.Files
	for _, answer := range []string{"n", "y", ""} {
		original, err := intent.ReadFiles(root)
		must(t, err)
		c, err := original.Draft()
		must(t, err)
		session, err := profile.OpenDesired(ctx, root, c)
		must(t, err)
		defer session.Close()
		if answer == "n" {
			// A handwritten Machine is usable from the original signers.
			// Reconciliation does not need, or receive, a Git writer.
			dir, e := session.Runtime()
			must(t, e)
			for _, name := range []string{"talosconfig", "kubeconfig", "flux"} {
				_, e = os.Stat(filepath.Join(dir, name))
				must(t, e)
			}
			if _, e = os.Stat(filepath.Join(dir, "git-writer")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("publisher present in reconciliation profile")
			}
			must(t, session.Verify(root, c))
		}
		s.Desired = c
		s.checkout, err = gitaccess.OpenEditable(ctx, root, c)
		must(t, err)
		var out bytes.Buffer
		ui := answers(answer)
		ui.out = &out
		next, desired, err := proposal(ctx, ui, original, c, session, "")
		must(t, err)
		if !bytes.Equal(next[declaredPath], original[declaredPath]) || desired.Cluster.Trust != (intent.Trust{}) || !desired.Machines["beacon"].NeedsDiscovery() {
			t.Fatal("observations in desired state")
		}
		previous := s.Revision()
		err = publish(ctx, s, remote, ui, original, next, desired)
		after, e := intent.ReadFiles(root)
		must(t, e)
		if answer == "n" {
			if !errors.Is(err, errCancelled) || previous != s.Revision() || remote.writes != 0 || !maps.EqualFunc(original, after, bytes.Equal) {
				t.Fatal("rejection changed the instance", err)
			}
			continue
		}
		must(t, err)
		must(t, session.Verify(root, desired))
		if remote.writes != 1 || remote.head != s.Revision() {
			t.Fatal("incorrect publication count")
		}
		if answer == "y" {
			patch, e := gitaccess.Diff(ctx, root, previous, s.Revision())
			must(t, e)
			if !bytes.HasPrefix(out.Bytes(), patch) || strings.Count(out.String(), "[y/N]") != 1 || !bytes.Contains(patch, []byte("kind: Machine")) || bytes.Contains(patch, []byte("PRIVATE KEY")) {
				t.Fatal("incomplete or unsafe Git review")
			}
			runtime := desired
			runtime.Cluster.Trust, e = session.Pins(desired)
			must(t, e)
			runtime.Cluster.Trust.Pending = intent.Installing
			runtime.Machines = map[string]intent.Machine{"beacon": machine(t)}
			cfg, e := session.MachineConfig(ctx, runtime)
			clear(cfg)
			must(t, e)
			published = after
		} else if out.Len() != 0 || previous != s.Revision() || !maps.EqualFunc(published, after, bytes.Equal) {
			t.Fatal("converged instance requested changes")
		}
	}
}

func TestTerminalSafety(t *testing.T) {
	for _, bad := range []string{"localhost", "alias", "root@192.0.2.3", "192.0.2.5:0", "192.0.2.5:022", "192.0.2.5:65536", "127.0.0.1", "::1", "192.0.2.5;"} {
		if _, _, err := parseAddress(bad); err == nil {
			t.Fatal("accepted invalid direct target")
		}
	}

	key := hostKey(t)
	probe := offeredHost(t, "192.0.2.10", 2222, key)
	verify := func(context.Context, string, uint16, string) (string, error) { return key, nil }
	ui := answers("", "192.0.2.10:2222", "root")
	name, target, err := ui.machine(t.Context(), true)
	must(t, err)
	target, err = verifyCandidate(t.Context(), probe, verify, target)
	must(t, err)
	if name != "beacon" || target.HostKey != key || target.User != "root" {
		t.Fatal("wrong guest")
	}
	target.HostKey = hostKey(t)
	if _, err = verifyCandidate(t.Context(), probe, verify, target); err == nil {
		t.Fatal("accepted a changed SSH key")
	}
}
