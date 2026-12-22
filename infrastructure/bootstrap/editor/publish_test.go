package editor

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"golang.org/x/crypto/ssh"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/declarations"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking"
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

func machine(t *testing.T) coreapi.Machine {
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	must(t, err)
	m := c.Machines["beacon"]
	m.Hostname = "beacon"
	m.Address = m.Provisioning.Address
	m.Provisioning = &coreapi.Provisioning{Address: m.Address, User: "debian", Port: 22, HostKey: hostKey(t), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	return m
}

type upstreamStub struct {
	head   string
	writes int
}

func (r *upstreamStub) Head(context.Context) (string, error) { return r.head, nil }
func (r *upstreamStub) Publish(_ context.Context, before, after string) error {
	if r.head != before || before == after {
		return gitaccess.ErrRevision
	}
	r.writes++
	r.head = after
	return nil
}

func fixture(t *testing.T) (instance.Config, *profile.Session, *transaction, *upstreamStub) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("CHOMAGE_PASSPHRASE", "synthetic local test passphrase")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := instance.Config{Machines: map[string]coreapi.Machine{},
		Cluster: instance.Cluster{Name: "synthetic", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2"},
		GitOps:  &coreapi.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", Branch: "main"}}
	s, k, err := profile.New(t.Context(), c, profile.InitialKeys{})
	must(t, err)
	t.Cleanup(s.Close)
	docs := resources.Files{}
	must(t, instance.PutKeys(docs, k))
	ring := docs[declarations.KeysFile]
	cluster, err := resources.Encode(distribution.NewResource("Cluster", c.Cluster.Name, c.ClusterResource()))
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
	return c, s, &transaction{current: c, checkout: repo, remote: remote}, remote
}

func answers(values ...string) review.Terminal {
	return review.Terminal{Out: io.Discard, Line: func(context.Context) (string, error) {
		if len(values) == 0 {
			return "", io.EOF
		}
		first := values[0]
		values = values[1:]
		return first, nil
	}}
}

func TestReviewedMachineAndCleanRerun(t *testing.T) {
	ctx := t.Context()
	_, initial, s, remote := fixture(t)
	initial.Close()
	root := s.checkout.Directory()
	path := filepath.Join(root, declaredPath)
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, declaration(t, "\n# Keep this comment"), 0600))
	original, err := resources.ReadFiles(root)
	must(t, err)
	c, err := instance.Draft(original)
	must(t, err)
	if c.Machines["beacon"].Role != "" {
		t.Fatal("machine alone joined a cluster")
	}
	s.checkout, err = gitaccess.OpenEditable(ctx, root, c)
	must(t, err)
	s.current = c
	keys, err := profile.OpenDesired(ctx, root, c)
	must(t, err)
	defer keys.Close()
	networkUI := answers("", "")
	var output bytes.Buffer
	networkUI.Out = &output
	next, c, err := proposal(ctx, networkUI, original, c, keys, "network")
	must(t, err)
	if c.Cluster.Network != "backbone" || !strings.Contains(output.String(), "management network for Cluster "+c.Cluster.Name) {
		t.Fatal("first network was not announced and selected in the same edit")
	}
	withNetwork := next["beacon.yaml"]
	if !bytes.Equal(bytes.Replace(withNetwork, []byte("  network: backbone\n"), nil, 1), original["beacon.yaml"]) {
		t.Fatal("selecting a network changed other content in the Cluster file")
	}
	next, c, err = proposal(ctx, answers("", "controlplane"), next, c, keys, "clustermember")
	must(t, err)
	next, c, err = proposal(ctx, answers("", "-", "laptop", "10.68.0.42", "", ""), next, c, keys, "networkmember")
	must(t, err)
	if peer, ok := c.NetworkMembers["laptop"]; !ok || peer.Machine != "" || peer.Network != "backbone" {
		t.Fatal("expected an external peer on the default network")
	}
	next, c, err = proposal(ctx, answers("", "", "", "10.68.0.1", "192.0.2.10:51820", "yes", ""), next, c, keys, "networkmember")
	must(t, err)
	if !bytes.HasPrefix(next[declaredPath], original[declaredPath]) || !bytes.Equal(next["beacon.yaml"], withNetwork) {
		t.Fatal("rewrote the Machine or used its name as a filename")
	}
	for kind, name := range map[string]string{"ClusterMember": "beacon", "NetworkMember": "beacon-backbone", "Key": "beacon-backbone-wireguard"} {
		dest, e := instance.Lookup(next, kind, name)
		must(t, e)
		if dest != declaredPath {
			t.Fatalf("%s was written to %q instead of the Machine file", kind, dest)
		}
	}
	next, c, err = proposal(ctx, answers("", "-", "office", "10.68.0.9", "192.0.2.99:51999", "", "192.168.40.0/24"), next, c, keys, "networkmember")
	must(t, err)
	next, c, err = proposal(ctx, answers("home", "10.69.0.0/24"), next, c, keys, "network")
	must(t, err)
	if c.Cluster.Network != "backbone" || !bytes.Equal(next["beacon.yaml"], withNetwork) {
		t.Fatal("creating a second network changed the management network")
	}
	next, c, err = proposal(ctx, answers("home", "", "", "10.69.0.1", "192.0.2.10:51821", "", "192.168.1.0/24"), next, c, keys, "networkmember")
	must(t, err)
	next, c, err = proposal(ctx, answers("home", "-", "laptop-home", "10.69.0.2", "", ""), next, c, keys, "networkmember")
	must(t, err)
	if len(c.ClusterAccess) != 0 {
		t.Fatal("memberships generated explicit grants")
	}
	if _, _, e := proposal(ctx, answers("laptop-home", "", "kubernetes"), next, c, keys, "clusteraccess"); e == nil {
		t.Fatal("accepted a peer from a secondary network")
	}
	for _, apis := range []string{"etcd", "6443", "talos,talos"} {
		if _, _, e := proposal(ctx, answers("laptop", "", apis), next, c, keys, "clusteraccess"); e == nil {
			t.Fatalf("accepted invalid APIs %q", apis)
		}
	}
	next, c, err = proposal(ctx, answers("laptop", "", "kubernetes, talos"), next, c, keys, "clusteraccess")
	must(t, err)
	dest, err := instance.Lookup(next, "ClusterAccess", "laptop")
	must(t, err)
	if dest != "laptop.yaml" || c.ClusterAccess["laptop"].NetworkMember != "laptop" {
		t.Fatal("expected the grant alongside the laptop")
	}
	prev := s.checkout.Revision()
	err = s.publish(ctx, answers("n"), original, next, c)
	after, e := resources.ReadFiles(root)
	must(t, e)
	if !errors.Is(err, review.ErrDeclined) || prev != s.checkout.Revision() || remote.writes != 0 || !maps.EqualFunc(original, after, bytes.Equal) {
		t.Fatal("rejection changed the instance", err)
	}
	var out bytes.Buffer
	ui := answers("y")
	ui.Out = &out
	must(t, s.publish(ctx, ui, original, next, c))
	patch, e := gitaccess.Diff(ctx, root, prev, s.checkout.Revision())
	must(t, e)
	if !bytes.HasPrefix(out.Bytes(), patch) || strings.Count(out.String(), "[y/N]") != 1 || !bytes.Contains(patch, []byte("kind: NetworkMember")) || !bytes.Contains(patch, []byte("kind: Key")) || bytes.Contains(patch, []byte("PRIVATE KEY")) {
		t.Fatal("unsafe or incomplete diff")
	}
	t.Setenv("HOME", t.TempDir())
	recovered, e := profile.OpenDesired(ctx, root, c)
	must(t, e)
	defer recovered.Close()
	runtime, e := recovered.Bootstrap(ctx)
	must(t, e)
	if !networkplan.TunnelKey(runtime.Tunnel.External["10.68.0.42"]) || len(runtime.Tunnel.Peers) != 1 {
		t.Fatal("expected an independent external peer")
	}
	if runtime.NodeAddress("beacon") != "10.68.0.1" || runtime.Tunnel.Operator.Address != "10.68.0.254" {
		t.Fatal("wrong private management endpoint")
	}
	gitReader, e := recovered.Reader()
	must(t, e)
	key, e := recovered.OperatorKey(runtime)
	clear(key)
	must(t, e)
	runtime.Cluster.Trust.Pending = instance.Installing
	runtime.Machines = map[string]coreapi.Machine{"beacon": machine(t)}
	cfg, e := recovered.MachineConfig(ctx, runtime)
	defer clear(cfg)
	must(t, e)
	if !bytes.Contains(cfg, []byte("RoutingRuleConfig")) || bytes.Count(cfg, []byte("kind: WireguardConfig")) != 2 {
		t.Fatal("missing isolated secondary interface")
	}
	release, e := artifacts.Select(runtime.Cluster.Talos, runtime.Machines["beacon"].Arch)
	must(t, e)
	must(t, talosconfig.VerifySingle(runtime, release.Installer, cfg))
	runtime.Cluster.Trust.Pending = ""
	runtime.Cluster.Trust.SystemUID = "78591404-c5b9-453b-a553-186dc2b343a5"
	reader, hosts, writer, e := recovered.DeliveryKeys(runtime)
	must(t, e)
	defer clear(reader)
	defer clear(writer)
	if (len(writer) != 0) != distribution.Includes("editor") || bytes.Equal(writer, reader) {
		t.Fatal("only the editor should receive a dedicated repository writer")
	}
	pin, e := os.ReadFile(filepath.Join(gitReader.Dir, "known_hosts"))
	must(t, e)
	if !bytes.Equal(pin, hosts) || !bytes.Equal(gitReader.Reader, reader) || gitReader.Bootstrap != nil {
		t.Fatal("unexpected Git reader credentials")
	}
	other := runtime
	other.Cluster.Name = "other"
	if _, _, _, err := recovered.DeliveryKeys(other); err == nil {
		t.Fatal("issued Git credentials for another cluster")
	}
	unchanged, e := recovered.WithNetworks(cfg, runtime, "beacon", nil)
	must(t, e)
	if unchanged != nil {
		t.Fatal("fresh secondary interface would change on a second pass")
	}
	foreign := bytes.Replace(cfg, []byte("action: prohibit"), []byte("action: unreachable"), 1)
	defer clear(foreign)
	if _, e := recovered.WithNetworks(foreign, runtime, "beacon", nil); e == nil {
		t.Fatal("overwrote a foreign routing rule")
	}
	backbone := runtime
	backbone.Additional = nil
	removed, e := talosconfig.WithNetworks(cfg, backbone, "beacon", nil, nil)
	defer clear(removed)
	must(t, e)
	if bytes.Contains(removed, []byte("RoutingRuleConfig")) || bytes.Count(removed, []byte("kind: WireguardConfig")) != 1 {
		t.Fatal("removal affected the wrong documents")
	}
	checkClusterAccess(t, removed, backbone)
	restored, e := recovered.WithNetworks(removed, runtime, "beacon", nil)
	defer clear(restored)
	must(t, e)
	first, e := talosconfig.ConfigDigest(cfg)
	must(t, e)
	second, e := talosconfig.ConfigDigest(restored)
	must(t, e)
	if first != second {
		t.Fatal("re-adding the home VPN changed the machine configuration")
	}
	home, e := profile.WireGuardConfig(root, "laptop-home")
	defer clear(home)
	must(t, e)
	if !bytes.Contains(home, []byte("AllowedIPs = 10.69.0.1/32, 192.168.1.0/24")) || bytes.Contains(home, []byte("10.68.")) {
		t.Fatal("home export crosses networks")
	}
	checkExternalExport(t, root, runtime.Tunnel)
	must(t, recovered.Verify(root, c))
	configs, pairs, err := recovered.GatewayProfiles(ctx, runtime)
	must(t, err)
	pair := pairs["beacon"]
	if pair == nil || !bytes.Equal(gitReader.Reader, reader) || recovered.HasPublisher() {
		t.Fatal("watcher did not retain only the reader and gateway clients")
	}
	must(t, observe.CheckProfiles(configs["beacon"], pair.Talos, pair.Kubernetes))
	recovered.Close()
	if len(bytes.Trim(pair.Talos, "\x00")) != 0 || len(bytes.Trim(pair.Kubernetes, "\x00")) != 0 {
		t.Fatal("retained gateway credentials after close")
	}
	must(t, s.publish(ctx, answers(), next, next, c))
	if remote.writes != 1 || remote.head != s.checkout.Revision() {
		t.Fatal("unexpected repeat publication")
	}
}

func checkClusterAccess(t *testing.T, cfg []byte, runtime instance.Config) {
	t.Helper()
	kube, talos := []byte("chomage-access-kubernetes"), []byte("chomage-access-talos")
	if !bytes.Contains(cfg, kube) || !bytes.Contains(cfg, talos) || bytes.Count(cfg, []byte("subnet: 10.68.0.42/32")) != 2 {
		t.Fatal("expected only the laptop on both API rules")
	}
	foreign := bytes.Replace(cfg, []byte("subnet: 10.68.0.42/32"), []byte("subnet: 0.0.0.0/0"), 1)
	defer clear(foreign)
	runtime.ClusterAccess = nil
	if _, err := talosconfig.WithNetworks(foreign, runtime, "beacon", nil, nil); err == nil {
		t.Fatal("adopted a foreign rule")
	}
	revoked, err := talosconfig.WithNetworks(cfg, runtime, "beacon", nil, nil)
	must(t, err)
	defer clear(revoked)
	if len(revoked) == 0 || bytes.Contains(revoked, kube) || bytes.Contains(revoked, talos) {
		t.Fatal("revocation left an explicit rule")
	}
	grant := networkingapi.ClusterAccess{Cluster: runtime.Cluster.Name, NetworkMember: "laptop", APIs: []string{"kubernetes"}}
	runtime.ClusterAccess = map[string]networkingapi.ClusterAccess{"one": grant, "two": grant}
	limited, err := talosconfig.WithNetworks(revoked, runtime, "beacon", nil, nil)
	must(t, err)
	defer clear(limited)
	if !bytes.Contains(limited, kube) || bytes.Contains(limited, talos) || bytes.Count(limited, []byte("subnet: 10.68.0.42/32")) != 1 {
		t.Fatal("overlapping grants should only allow Kubernetes once")
	}
	delete(runtime.ClusterAccess, "one")
	if out, err := talosconfig.WithNetworks(limited, runtime, "beacon", nil, nil); err != nil || out != nil {
		t.Fatal("redundant grant removal changed the machine", err)
	}
	grant.APIs = []string{"talos", "kubernetes"}
	runtime.ClusterAccess["two"] = grant
	restored, err := talosconfig.WithNetworks(limited, runtime, "beacon", nil, nil)
	defer clear(restored)
	must(t, err)
	want, err := talosconfig.ConfigDigest(cfg)
	must(t, err)
	got, err := talosconfig.ConfigDigest(restored)
	must(t, err)
	if want != got {
		t.Fatal("grant cycle changed unrelated configuration")
	}
}

func checkExternalExport(t *testing.T, root string, tunnel *networkplan.ResolvedNetwork) {
	t.Helper()
	cfg, e := profile.WireGuardConfig(root, "laptop")
	must(t, e)
	defer clear(cfg)
	prefix := []byte("[Interface]\nAddress = 10.68.0.42/32\nPrivateKey = ")
	encoded, rest, found := bytes.Cut(bytes.TrimPrefix(cfg, prefix), []byte("\n"))
	if !bytes.HasPrefix(cfg, prefix) || !found || string(rest) != "\n[Peer]\nPublicKey = "+tunnel.Peers["beacon"].PublicKey+"\nEndpoint = 192.0.2.10:51820\nAllowedIPs = 10.68.0.1/32\nPersistentKeepalive = 25\n\n[Peer]\nPublicKey = "+tunnel.External["10.68.0.9"]+"\nEndpoint = 192.0.2.99:51999\nAllowedIPs = 10.68.0.9/32, 192.168.40.0/24\nPersistentKeepalive = 25\n" {
		t.Fatal("wrong WireGuard client address or direct peers")
	}
	raw, e := base64.StdEncoding.Strict().AppendDecode(nil, encoded)
	defer clear(raw)
	must(t, e)
	pub, e := networking.PublicKey(raw)
	if e != nil || pub != tunnel.External["10.68.0.42"] {
		t.Fatal("exported identity does not match the external peer")
	}
	office, e := profile.WireGuardConfig(root, "office")
	must(t, e)
	defer clear(office)
	if !bytes.Contains(office, []byte("ListenPort = 51999\n")) || !bytes.Contains(office, []byte("PublicKey = "+pub+"\nAllowedIPs = 10.68.0.42/32\n")) {
		t.Fatal("missing return route to the roaming laptop")
	}
	for _, name := range []string{"beacon-backbone", "missing"} {
		if b, e := profile.WireGuardConfig(root, name); e == nil || len(b) != 0 {
			t.Fatal("exported a non-external member")
		}
	}
}

func TestTerminalSafety(t *testing.T) {
	for _, bad := range []string{"localhost", "alias", "root@192.0.2.3", "192.0.2.5:0", "192.0.2.5:022", "192.0.2.5:65536", "127.0.0.1", "::1", "192.0.2.5;"} {
		if _, _, err := parseAddress(bad); err == nil {
			t.Fatal("accepted invalid direct target")
		}
	}

	name, m, err := (form{answers("", "")}).machine(t.Context())
	must(t, err)
	if name != "beacon" || m.Provisioning != nil {
		t.Fatal("empty SSH target enabled provisioning")
	}
	name, m, err = (form{answers("", "192.0.2.10:2222", "root")}).machine(t.Context())
	must(t, err)
	if name != "beacon" || m.Provisioning == nil || m.Provisioning.Address != "192.0.2.10" || m.Provisioning.Port != 2222 || m.Provisioning.User != "root" {
		t.Fatal("wrong guest")
	}
}

func TestCreateKubernetesAccess(t *testing.T) {
	c, keys, s, remote := fixture(t)
	root := s.checkout.Directory()
	files, err := resources.ReadFiles(root)
	must(t, err)
	ctx := t.Context()
	ui := answers("alice", "", "development, qa", "", "pods, pods/log", "get, list", "qa", "apps", "deployments/scale", "get, patch", "")
	next, updated, err := proposal(ctx, ui, files, c, keys, "kubernetesaccess")
	must(t, err)
	grant := updated.KubernetesAccess["alice"]
	if len(grant.Rules) != 2 || len(grant.Rules[0].Namespaces) != 2 ||
		len(updated.ClusterAccess) != 0 || len(next) != len(files)+1 || !bytes.Equal(next["beacon.yaml"], files["beacon.yaml"]) {
		t.Fatal("unexpected access edit")
	}
	_, wide, err := proposal(ctx, answers("reader", "view"), files, c, keys, "kubernetesaccess")
	must(t, err)
	if wide.KubernetesAccess["reader"].ClusterRole != "view" {
		t.Fatal("missing cluster role")
	}
	if _, _, err := proposal(ctx, answers("alice", "", "qa", "", "secrets", "get", ""), files, c, keys, "kubernetesaccess"); err == nil {
		t.Fatal("unsafe proposal accepted")
	}
	if err := s.publish(ctx, answers("n"), files, next, updated); !errors.Is(err, review.ErrDeclined) || remote.writes != 0 {
		t.Fatal("decline published a change", err)
	}
	must(t, s.publish(ctx, answers("y"), files, next, updated))
	if remote.writes != 1 {
		t.Fatal("expected a single reviewed publication")
	}
}
