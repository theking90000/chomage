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
	"reflect"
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

func fixture(t *testing.T) (intent.Config, *profile.Session, *journal, *upstreamStub) {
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
	ring, err := intent.Encode(intent.NewResource("Keyring", c.Cluster.Name, k))
	must(t, err)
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
	return c, s, &journal{checkout: repo, remote: remote}, remote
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

func TestInterruptedPublication(t *testing.T) {
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	c, s, j, remote := fixture(t)
	target := c
	target.Machines = map[string]intent.Machine{"beacon": machine(t)}
	prepared, ring, err := s.Prepare(t.Context(), target)
	must(t, err)
	files, err := intent.ReadFiles(j.checkout.Directory())
	must(t, err)
	if _, err = resources(files, c, prepared, ring); !errors.Is(err, errCheckpoint) {
		t.Fatal("enrollment silently introduced a machine")
	}
	c, err = answers("beacon", target.Machines["beacon"].Address, "debian").declare(t.Context(), &j.checkout, c, "machine")
	must(t, err)
	before := j.checkout.Revision()
	remote.head = before
	files, err = intent.ReadFiles(j.checkout.Directory())
	must(t, err)
	bad := prepared
	bad.Machines = maps.Clone(prepared.Machines)
	bad.Cluster.Name = "other"
	if _, err = resources(files, c, bad, ring); err == nil {
		t.Fatal("retargeted checkpoint")
	}
	remote.fail = true
	if err = j.record(t.Context(), c, prepared, ring); err == nil || remote.head != before || j.checkout.Revision() == before {
		t.Fatal("interruption lost local state or reported publication")
	}
	if err = j.verify(t.Context(), prepared); !errors.Is(err, errRevision) {
		t.Fatal("fresh local commit allowed a machine operation")
	}
	candidate, err := intent.ReadFiles(j.checkout.Directory())
	must(t, err)
	if !reflect.DeepEqual(candidate.Names(), []string{"beacon-1.yaml", "beacon.yaml"}) {
		t.Fatal("overwrote a colliding resource or lost original names")
	}
	delete(candidate, "beacon-1.yaml")
	if _, err := candidate.Draft(); err == nil || !strings.Contains(err.Error(), "Machine is missing") {
		t.Fatal("missing Machine did not explain pending Git resources", err)
	}
	restored, err := profile.Open(j.checkout.Directory(), prepared)
	must(t, err)
	restored.Close()
	remote.fail = false
	if err = j.synchronize(t.Context(), prepared, answers("")); !errors.Is(err, errCancelled) || remote.writes != 1 {
		t.Fatal("published without approval")
	}
	must(t, j.synchronize(t.Context(), prepared, answers("publish synthetic")))
	must(t, j.synchronize(t.Context(), prepared, answers()))
	if remote.writes != 2 || remote.head != j.checkout.Revision() {
		t.Fatal("unexpected push count")
	}
	remote.head = before
	if err = j.verify(t.Context(), prepared); !errors.Is(err, errRevision) {
		t.Fatal("accepted a remote rollback")
	}
}

func TestTerminalSafety(t *testing.T) {
	for _, bad := range []string{"localhost", "alias", "root@192.0.2.3", "192.0.2.5:0", "192.0.2.5:022", "192.0.2.5:65536", "127.0.0.1", "::1", "192.0.2.5;"} {
		if _, _, err := parseAddress(bad); err == nil {
			t.Fatal("accepted invalid direct target")
		}
	}
	key := hostKey(t)
	verify := func(_ context.Context, ip string, port uint16, pin string) (string, error) {
		if ip != "192.0.2.10" || port != 2222 || pin != "console" {
			t.Fatal("changed the operator input")
		}
		return key, nil
	}
	ui := answers("", "192.0.2.10:2222", "root", "console")
	name, target, err := ui.machine(t.Context(), true)
	must(t, err)
	target, err = ui.verifyCandidate(t.Context(), offeredHost(t, "192.0.2.10", 2222, key), verify, target)
	must(t, err)
	if name != "beacon" || target.HostKey != key || target.User != "root" {
		t.Fatal("wrong enrollment")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = answers("erase beacon").confirm(ctx, "disk", "erase beacon"); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if err = answers("yes").confirm(t.Context(), "disk", "erase beacon"); !errors.Is(err, errCancelled) {
		t.Fatal("accepted generic consent")
	}
}
