package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"go.yaml.in/yaml/v4"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/chart"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/etcd"
	source "github.com/theking90000/chomage/packages/git"
	"github.com/theking90000/chomage/packages/git/editor"
	"github.com/theking90000/chomage/packages/identity"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
	"github.com/theking90000/chomage/runner"
)

func repo(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+role+"_NAME", "Chomage test")
		t.Setenv("GIT_"+role+"_EMAIL", "test@example.org")
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func invoke(t *testing.T, action, count string, answers ...string) *editor.Session {
	t.Helper()
	var output bytes.Buffer
	err := run(action, strings.NewReader(strings.Join(answers, "\n")+"\n"), &output)
	if err != nil {
		t.Fatalf("%s: %v\n%s", action, err, output.String())
	}
	if strings.Contains(output.String(), "BEGIN OPENSSH PRIVATE KEY") {
		t.Fatal("printed private key")
	}
	if strings.Contains(output.String(), "test-password") {
		t.Fatal("printed passphrase")
	}
	n, err := git(nil, "rev-list", "--count", "HEAD")
	check(t, err)
	if n != count {
		t.Fatalf("got %s commits, expected %s", n, count)
	}
	head, err := cleanHead()
	check(t, err)
	s, err := editor.Open(".", head)
	check(t, err)
	return s
}

type verifyCluster struct{ key []byte }

func (v verifyCluster) Reconcile(ctx context.Context) (base.Result, error) {
	for _, role := range []string{"control", "worker"} {
		if _, err := talos.Current(ctx, role); err != nil {
			return base.Result{}, err
		}
	}
	key, err := credentials.Resolve(ctx, credentials.Ref{Name: "node01-ssh"})
	if err != nil {
		return base.Result{}, err
	}
	if !bytes.Equal(key, v.key) {
		return base.Result{State: base.Blocked, Message: "SSH key mismatch"}, nil
	}
	return base.Result{State: base.Converged}, nil
}

func TestSetup(t *testing.T) {
	repo(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	block, err := ssh.MarshalPrivateKey(priv, "test")
	check(t, err)
	key := pem.EncodeToMemory(block)
	path := filepath.Join(t.TempDir(), "key")
	check(t, os.WriteFile(path, key, 0600))
	const pass = "test-password"
	invoke(t, "init", "2", "", "personal", pass, pass, "", "y", "", "192.0.2.10", "", "n", path, "", "n", "y")
	files, err := git(nil, "ls-files")
	check(t, err)
	if files != "cluster.yaml\nidentities.yaml\nnetwork.yaml\nnode01.yaml" {
		t.Fatalf("unexpected setup files: %s", files)
	}
	tree, err := git(nil, "ls-tree", "HEAD^")
	check(t, err)
	if tree != "" {
		t.Fatal("initial commit was not empty")
	}
	if err := run("init", strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "cluster already exists") {
		t.Fatal("allowed second cluster")
	}
	s := invoke(t, "machine add", "3", pass, "", "n", "192.0.2.11", "", "", "", "", "y")
	kube, err := s.Get(id("kubernetes", "KubernetesConfiguration", "prod-services"))
	check(t, err)
	for field, cidr := range map[string]string{"podSubnets": "10.244.0.0/16", "serviceSubnets": "10.96.0.0/12"} {
		if !reflect.DeepEqual(kube.Spec()[field], []any{cidr}) {
			t.Fatalf("unexpected %s: %v", field, kube.Spec()[field])
		}
	}
	for name, addr := range map[string]string{"workstation": "10.68.0.1", "node01": "10.68.0.2", "node02": "10.68.0.3"} {
		r, err := s.Get(id("networking", "NetworkMember", name))
		check(t, err)
		if r.Spec()["address"] != addr {
			t.Fatal("wrong address for", name)
		}
	}
	r, err := s.Get(id("talos", "TalosEnrollment", "node02"))
	check(t, err)
	if r.Spec()["configuration"] != "worker" {
		t.Fatal("expected worker")
	}
	t.Setenv("CHOMAGE_IDENTITY_personal", pass)
	var host server.Reconciler
	defer host.Destroy()
	root := compose.Sequential{
		compose.Group{credentials.New(), identity.Resources(), etcd.New(), kubernetes.New(), machine.New(), network.Resources(), talos.New(), talosenrollment.Resources()},
		source.Reconciler{}, identity.New(compose.Sequential{network.New(), verifyCluster{key}}),
	}
	result, err := runner.Run(server.WithChild(t.Context(), root), &host)
	check(t, err)
	if result.State != base.Converged {
		t.Fatal(result)
	}
	hosts := filepath.Join(t.TempDir(), "known_hosts")
	pub, err := ssh.NewPublicKey(priv.Public())
	check(t, err)
	known := "example.org " + string(ssh.MarshalAuthorizedKey(pub))
	check(t, os.WriteFile(hosts, []byte(known), 0600))
	s = invoke(t, "operator add", "4", pass, "", "", "0.1.42", "y", "ssh://git@example.org/owner/repo.git", "", "n", path, hosts, "y")
	repo, err := s.Get(id("packages", "Repository", "official"))
	check(t, err)
	pkg, err := s.Get(id("packages", "Package", "chomage-operator"))
	check(t, err)
	fields := pkg.Spec()
	if repo.Spec()["url"] != "oci://ghcr.io/theking90000/chomage" || fields["repositoryRef"].(spec)["name"] != "official" || fields["version"] != "0.1.42" || fields["chart"] != "chomage-operator" || fields["values"].(spec)["identity"].(spec)["credential"] != "prod-operator" {
		t.Fatal("incorrect operator package")
	}
	sync, err := s.Get(id("git", "GitSync", "prod-sync"))
	check(t, err)
	if sync.Spec()["credentials"] != "prod-deploy" || sync.Spec()["branch"] != "main" {
		t.Fatal("missing sync configuration")
	}
	_, deploy := readDeploy(t, known)
	if !bytes.Equal(deploy, key) {
		t.Fatal("imported deploy key changed")
	}
	s = invoke(t, "credential add", "5", pass, "backup", path, "", "y")
	w := unlocked(t, s, pass)
	for _, name := range []string{"prod-secret", "prod-trust", "workstation-wireguard", "node01-wireguard", "node02-wireguard", "node01-ssh", "node02-ssh", "backup"} {
		admin, err := w.decrypt(name, w.personal)
		check(t, err)
		shared, err := w.decrypt(name, w.op)
		check(t, err)
		if !bytes.Equal(admin, shared) {
			t.Fatalf("different plaintext for %s", name)
		}
	}
	for _, name := range []string{"prod-talos", "prod-etcd", "prod-kubernetes", "prod-operator"} {
		_, err := w.decrypt(name, w.personal)
		check(t, err)
		if _, err = w.decrypt(name, w.op); !errors.Is(err, cryptography.ErrNoMatchingIdentity) {
			t.Fatalf("expected personal access only for %s", name)
		}
	}
	invoke(t, "identity create", "6", "other", pass, pass, "y")
	groups := map[string][]string{
		"identities.yaml": {"Identity/personal", "Identity/other", "Credential/backup"},
		"cluster.yaml": {
			"Cluster/prod", "KubernetesConfiguration/prod-services", "EtcdConfiguration/prod-store",
			"TalosConfiguration/control", "TalosConfiguration/worker", "Repository/official", "Package/chomage-operator", "GitSync/prod-sync",
			"Credential/prod-talos", "Credential/prod-secret", "Credential/prod-trust", "Credential/prod-etcd",
			"Credential/prod-kubernetes", "Credential/prod-operator", "Credential/prod-deploy",
		},
		"network.yaml": {"Network/prod-net", "NetworkMember/workstation", "Credential/workstation-wireguard"},
	}
	for _, name := range []string{"node01", "node02"} {
		groups[name+".yaml"] = []string{"NetworkMember/" + name, "Machine/" + name, "TalosEnrollment/" + name, "Credential/" + name + "-ssh", "Credential/" + name + "-wireguard"}
	}
	assertGroups(t, groups)
}

func assertGroups(t *testing.T, groups map[string][]string) {
	files, err := filepath.Glob("*.yaml")
	check(t, err)
	if len(files) != len(groups) {
		t.Fatal(files)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		check(t, err)
		want := groups[file]
		for _, doc := range bytes.Split(data, []byte("\n---\n")) {
			var r struct {
				Kind     string
				Metadata struct{ Name string }
			}
			check(t, yaml.Load(doc, &r))
			key := r.Kind + "/" + r.Metadata.Name
			i := slices.Index(want, key)
			if i < 0 {
				t.Fatalf("unexpected %s in %s", key, file)
			}
			want = slices.Delete(want, i, i+1)
		}
		if len(want) != 0 {
			t.Fatalf("missing in %s: %v", file, want)
		}
		if bytes.Contains(data, []byte("BEGIN OPENSSH PRIVATE KEY")) || bytes.Contains(data, []byte("test-password")) || bytes.Contains(data, []byte("AGE-SECRET-KEY")) {
			t.Fatal("plaintext in", file)
		}
	}
}

func TestCancelAndDirtyIndex(t *testing.T) {
	repo(t)
	invoke(t, "init", "1", "", "", "test-password", "test-password", "", "n", "n", "n")
	check(t, os.WriteFile("existing", []byte("keep"), 0600))
	_, err := git(nil, "add", "existing")
	check(t, err)
	if err = run("init", strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "stash") {
		t.Fatal(err)
	}
	status, err := git(nil, "status", "--porcelain")
	check(t, err)
	if status != "A  existing" {
		t.Fatal(status)
	}
}

func readDeploy(t *testing.T, known string) (context.Context, []byte) {
	// Verify that only the operator identity directly unlocks the Flux credential.
	var host server.Reconciler
	t.Cleanup(host.Destroy)
	observed := &capture{}
	root := compose.Sequential{compose.Group{chart.Resources(), credentials.New(), identity.Resources()}, source.Reconciler{}, identity.New(observed)}
	result, err := runner.Run(server.WithChild(t.Context(), root), &host)
	check(t, err)
	if result.State != base.Converged {
		t.Fatal(result)
	}
	data, err := credentials.Resolve(observed.ctx, credentials.Ref{Name: "prod-operator"})
	check(t, err)
	op, err := age.ParseHybridIdentity(string(data))
	check(t, err)
	if _, err = credentials.Resolve(observed.ctx, credentials.Ref{Name: "prod-deploy"}); err == nil {
		t.Fatal("deploy key encrypted directly to personal identity")
	}
	payload, err := credentials.Resolve(credentials.WithIdentities(observed.ctx, op), credentials.Ref{Name: "prod-deploy"})
	check(t, err)
	var fields map[string]string
	check(t, yaml.Load(payload, &fields))
	if fields["known_hosts"] != known {
		t.Fatal("invalid Flux SSH payload")
	}
	return observed.ctx, []byte(fields["identity"])
}

type capture struct{ ctx context.Context }

func (c *capture) Reconcile(ctx context.Context) (base.Result, error) {
	c.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestGeneratedSSHKeys(t *testing.T) {
	repo(t)
	const pass = "test-password"
	t.Setenv("CHOMAGE_IDENTITY_personal", pass)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	host, err := ssh.NewPublicKey(pub)
	check(t, err)
	known := "example.org " + string(ssh.MarshalAuthorizedKey(host))
	check(t, os.WriteFile(filepath.Join(os.Getenv("HOME"), "known_hosts"), []byte(known), 0600))
	answers := []string{
		"", "", pass, pass, "", "y",
		"", "192.0.2.10", "", "y", "y", "",
		"y", "", "", "0.1.42", "y", "ssh://git@example.org/owner/repo.git", "", "y", "y", "~/known_hosts", "y",
	}
	var out bytes.Buffer
	check(t, run("init", strings.NewReader(strings.Join(answers, "\n")+"\n"), &out))
	ctx, deploy := readDeploy(t, known)
	machine, err := credentials.Resolve(ctx, credentials.Ref{Name: "node01-ssh"})
	check(t, err)
	var keys []string
	for comment, raw := range map[string][]byte{"chomage-node01": machine, "chomage-prod-deploy": deploy} {
		signer, err := ssh.ParsePrivateKey(raw)
		check(t, err)
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
		if signer.PublicKey().Type() != ssh.KeyAlgoED25519 || !strings.Contains(out.String(), "\n"+line+" "+comment+"\n") {
			t.Fatalf("missing public key for %s", comment)
		}
		keys = append(keys, line)
	}
	if keys[0] == keys[1] || strings.Contains(out.String(), "PRIVATE KEY") {
		t.Fatal("reused key or exposed private key")
	}
	entries, err := os.ReadDir(".")
	check(t, err)
	if len(entries) != 5 {
		t.Fatal("expected only .git and four manifests")
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		data, err := os.ReadFile(entry.Name())
		check(t, err)
		if bytes.Contains(data, []byte("PRIVATE KEY")) {
			t.Fatal("plaintext private key in", entry.Name())
		}
	}
}

func unlocked(t *testing.T, s *editor.Session, pass string) *wizard {
	t.Helper()
	w := &wizard{Session: s, in: bufio.NewReader(strings.NewReader(pass + "\n")), out: io.Discard}
	check(t, w.unlock())
	check(t, w.loadOperatorKey("prod"))
	return w
}

func TestOperatorMigration(t *testing.T) {
	repo(t)
	const pass = "test-password"
	s := invoke(t, "init", "2", "", "", pass, pass, "", "y", "", "192.0.2.10", "", "y", "", "", "y", "", "", "main", "n", "y")
	w := unlocked(t, s, pass)
	pkg := id("packages", "Package", "chomage-operator")
	r, err := s.Get(pkg)
	check(t, err)
	if operatorIdentity(r.Spec()) != "prod-operator" {
		t.Fatal("missing identity without GitSync")
	}
	// Recreate a pre-delegation repository with one independently shared value.
	check(t, s.Delete(id("credentials", "Credential", "prod-operator")))
	check(t, s.Patch(pkg, spec{"values": spec{"identity": nil, "extra": "preserved"}}))
	other, err := age.GenerateHybridIdentity()
	check(t, err)
	original := map[string][]byte{}
	for _, name := range []string{"prod-secret", "prod-trust", "workstation-wireguard", "node01-wireguard", "node01-ssh"} {
		raw, err := w.decrypt(name, w.personal)
		check(t, err)
		original[name] = raw
		recipients := []age.Recipient{w.personal.Recipient()}
		if name == "prod-trust" {
			recipients = append(recipients, other.Recipient())
		}
		fields, err := encrypted(raw, recipients...)
		check(t, err)
		check(t, s.Patch(id("credentials", "Credential", name), fields))
	}
	patch, err := s.ToDiff()
	check(t, err)
	_, err = git(patch, "apply", "--index", "-")
	check(t, err)
	_, err = git(nil, "commit", "-m", "legacy setup")
	check(t, err)
	invoke(t, "operator add", "3", pass, "y", "n", "n")
	s = invoke(t, "operator add", "4", pass, "y", "n", "y")
	w = unlocked(t, s, pass)
	r, err = s.Get(pkg)
	check(t, err)
	if operatorIdentity(r.Spec()) != "prod-operator" || r.Spec()["values"].(spec)["extra"] != "preserved" {
		t.Fatal("incorrect package migration")
	}
	for name, want := range original {
		reader := w.op
		if name == "prod-trust" {
			reader = other
			if _, err = w.decrypt(name, w.op); !errors.Is(err, cryptography.ErrNoMatchingIdentity) {
				t.Fatal("changed custom recipients")
			}
		}
		for _, key := range []*age.HybridIdentity{w.personal, reader} {
			got, err := w.decrypt(name, key)
			check(t, err)
			if !bytes.Equal(got, want) {
				t.Fatalf("changed value of %s", name)
			}
		}
	}
	invoke(t, "operator add", "4", pass, "n")
	if err := w.prepareOperator("prod", spec{"values": spec{"identity": spec{"credential": "custom"}}}); err == nil {
		t.Fatal("accepted custom identity")
	}
	check(t, s.Delete(id("credentials", "Credential", "prod-operator")))
	if err := w.prepareOperator("prod", r.Spec()); err == nil {
		t.Fatal("replaced a missing referenced identity")
	}
}
