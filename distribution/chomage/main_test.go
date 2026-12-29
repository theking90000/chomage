package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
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
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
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
	key, err := credentials.Resolve(ctx, credentials.Ref{Name: "cedar-ssh"})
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
	invoke(t, "init", "2", "grove", "personal", pass, pass, "", "y", "cedar", "192.0.2.10", "", path, "", "n", "y")
	files, err := git(nil, "ls-files")
	check(t, err)
	if files != "cedar.yaml\ncluster.yaml\nidentities.yaml\nnetwork.yaml" {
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
	s := invoke(t, "machine add", "3", pass, "pine", "n", "192.0.2.11", "", path, "", "y")
	kube, err := s.Get(id("kubernetes", "KubernetesConfiguration", "grove-services"))
	check(t, err)
	for field, cidr := range map[string]string{"podSubnets": "10.244.0.0/16", "serviceSubnets": "10.96.0.0/12"} {
		if !reflect.DeepEqual(kube.Spec()[field], []any{cidr}) {
			t.Fatalf("unexpected %s: %v", field, kube.Spec()[field])
		}
	}
	for name, addr := range map[string]string{"desk": "10.68.0.1", "cedar": "10.68.0.2", "pine": "10.68.0.3"} {
		r, err := s.Get(id("networking", "NetworkMember", name))
		check(t, err)
		if r.Spec()["address"] != addr {
			t.Fatal("wrong address for", name)
		}
	}
	r, err := s.Get(id("talos", "TalosEnrollment", "pine"))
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
	s = invoke(t, "operator add", "4", pass, "", "y", "ssh://git@example.org/owner/repo.git", "", path, hosts, "y")
	sync, err := s.Get(id("git", "GitSync", "grove-sync"))
	check(t, err)
	if sync.Spec()["credentials"] != "grove-deploy" || sync.Spec()["branch"] != "main" {
		t.Fatal("missing sync configuration")
	}
	verifyDeploy(t, key, known)
	invoke(t, "credential add", "5", pass, "backup", path, "y")
	invoke(t, "identity create", "6", "other", pass, pass, "y")
	groups := map[string][]string{
		"identities.yaml": {"Identity/personal", "Identity/other", "Credential/backup"},
		"cluster.yaml": {
			"Cluster/grove", "KubernetesConfiguration/grove-services", "EtcdConfiguration/grove-store",
			"TalosConfiguration/control", "TalosConfiguration/worker", "Operator/grove", "GitSync/grove-sync",
			"Credential/grove-talos", "Credential/grove-secret", "Credential/grove-trust", "Credential/grove-etcd",
			"Credential/grove-kubernetes", "Credential/grove-operator", "Credential/grove-deploy",
		},
		"network.yaml": {"Network/grove-net", "NetworkMember/desk", "Credential/desk-wireguard"},
	}
	for _, name := range []string{"cedar", "pine"} {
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

func verifyDeploy(t *testing.T, key []byte, known string) {
	// Verify that only the operator identity directly unlocks the Flux credential.
	var host server.Reconciler
	defer host.Destroy()
	observed := &capture{}
	root := compose.Sequential{compose.Group{credentials.New(), identity.Resources()}, source.Reconciler{}, identity.New(observed)}
	result, err := runner.Run(server.WithChild(t.Context(), root), &host)
	check(t, err)
	if result.State != base.Converged {
		t.Fatal(result)
	}
	data, err := credentials.Resolve(observed.ctx, credentials.Ref{Name: "grove-operator"})
	check(t, err)
	op, err := age.ParseHybridIdentity(string(data))
	check(t, err)
	if _, err = credentials.Resolve(observed.ctx, credentials.Ref{Name: "grove-deploy"}); err == nil {
		t.Fatal("deploy key encrypted directly to personal identity")
	}
	payload, err := credentials.Resolve(credentials.WithIdentities(observed.ctx, op), credentials.Ref{Name: "grove-deploy"})
	check(t, err)
	var fields map[string]string
	check(t, yaml.Load(payload, &fields))
	if fields["identity"] != string(key) || fields["known_hosts"] != known {
		t.Fatal("invalid Flux SSH payload")
	}
}

type capture struct{ ctx context.Context }

func (c *capture) Reconcile(ctx context.Context) (base.Result, error) {
	c.ctx = ctx
	return base.Result{State: base.Converged}, nil
}
