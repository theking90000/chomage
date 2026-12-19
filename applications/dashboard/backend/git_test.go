package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func project(t *testing.T, dir string, hostKey []byte) []byte {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	if hostKey == nil {
		hostKey = ssh.MarshalAuthorizedKey(pub)
	}
	put(t, dir, "..version/repository", []byte(sampleRepo+"\n"))
	put(t, dir, "..version/identity", pem.EncodeToMemory(block))
	put(t, dir, "..version/known_hosts", append([]byte("git.example.invalid "), hostKey...))
	if err = os.Chmod(filepath.Join(dir, "..version", "identity"), 0440); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"..data": "..version", "repository": "..data/repository", "identity": "..data/identity", "known_hosts": "..data/known_hosts"} {
		if err = os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return hostKey
}

func TestProjectedSSHIdentity(t *testing.T) {
	dir := t.TempDir()
	hostKey := project(t, dir, nil)
	t.Setenv("HOME", "ambient-home")
	t.Setenv("PATH", "ambient-path")
	t.Setenv("SSH_AUTH_SOCK", "ambient-agent")
	t.Setenv("GIT_SSH_COMMAND", "ambient-command")
	r, err := projected(dir, sampleRepo)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(r.key)
	temp := t.TempDir()
	env, err := r.install(temp, "git-reader")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "ambient") {
		t.Fatal("ambient credentials inherited")
	}
	for _, required := range []string{"GIT_ALLOW_PROTOCOL=ssh", "StrictHostKeyChecking=yes", "IdentitiesOnly=yes", "IdentityAgent=none", "-F /dev/null", "HostKeyAlgorithms=ssh-ed25519"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("missing %s", required)
		}
	}
	st, err := os.Stat(filepath.Join(temp, "git-reader"))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("identity permissions")
	}
	for _, name := range []string{"*", "foreign.invalid", "git.example.invalid,alias"} {
		put(t, dir, "..version/known_hosts", append([]byte(name+" "), hostKey...))
		if _, err := projected(dir, sampleRepo); err == nil {
			t.Fatalf("accepted host %q", name)
		}
	}
	custom := "ssh://git@git.example.invalid:2222/team/project"
	put(t, dir, "..version/repository", []byte(custom))
	put(t, dir, "..version/known_hosts", append([]byte("[git.example.invalid]:2222 "), hostKey...))
	if _, err := projected(dir, custom); err != nil {
		t.Fatalf("rejected pinned custom SSH port: %v", err)
	}
	put(t, dir, "..version/known_hosts", append([]byte("git.example.invalid "), hostKey...))
	if _, err := projected(dir, custom); err == nil {
		t.Fatal("used the default SSH host for a custom port")
	}
	put(t, dir, "..version/repository", []byte(sampleRepo))
	if err = os.Chmod(filepath.Join(dir, "..version", "identity"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := projected(dir, sampleRepo); err == nil {
		t.Fatal("accepted world readable identity")
	}
}

func TestLocalTransportRestrictions(t *testing.T) {
	d, work := local(t, true)
	dir := d.opt.git.local
	if fixture(work) || fixture("/tmp") || fixture(dir+"/../bare.git") {
		t.Fatal("unrestricted local path")
	}
	for _, key := range []string{"CHOMAGE_REPOSITORY", "CHOMAGE_GIT_DIR", "CHOMAGE_ALLOW_EDITS", "CHOMAGE_OBSERVE", "CHOMAGE_WEB_DIR"} {
		t.Setenv(key, "")
	}
	t.Setenv("CHOMAGE_LOCAL_REPOSITORY", dir)
	opts, err := configure()
	if err != nil || opts.edit {
		t.Fatal("unsafe defaults")
	}
	t.Setenv("CHOMAGE_REPOSITORY", sampleRepo)
	if _, err := configure(); err == nil {
		t.Fatal("mixed local and remote credentials")
	}
	t.Setenv("CHOMAGE_REPOSITORY", "")
	t.Setenv("CHOMAGE_ALLOW_EDITS", "1")
	if _, err := configure(); err == nil {
		t.Fatal("ambiguous edit flag")
	}
	put(t, dir, "hooks/pre-receive", []byte("test sentinel"))
	if fixture(dir) {
		t.Fatal("accepted a fixture with hooks")
	}
	if err := os.Remove(filepath.Join(dir, "hooks/pre-receive")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "config", []byte("[core]\n bare = true\n[include]\n path = /dev/null\n"))
	if fixture(dir) {
		t.Fatal("accepted a fixture config include")
	}
	for _, bad := range []string{"ext::command", "file:///tmp/test", "git@host:repo.git", "https://host/project", "ssh://git@host:65536/proj", "ssh://git@host:0/proj", "ssh://git@host/../repo.git", sampleRepo + "?redirect=1", "ssh://other@git.example.invalid/user/repo.git"} {
		if validRemote(bad) {
			t.Fatal("accepted an unapproved remote")
		}
	}
}

func TestNoProductionEnvironmentOverrides(t *testing.T) {
	names := []string{"CHOMAGE_LOCAL_REPOSITORY", "CHOMAGE_GIT_DIR", "CHOMAGE_WEB_DIR", "CHOMAGE_REPOSITORY", "CHOMAGE_ALLOW_EDITS", "CHOMAGE_SYNC_NAMESPACE", "CHOMAGE_WORKLOAD_NAMESPACE", "CHOMAGE_FLUX_NAME", "CHOMAGE_OBSERVE"}
	for _, name := range names {
		t.Setenv(name, "")
	}
	opt, err := configure()
	if err != nil || opt.edit || opt.git.url != "" || opt.web != "/opt/chomage/web" || opt.platform.dir != "/var/run/chomage" {
		t.Fatal("unexpected dashboard configuration")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "true")
			if _, err := configure(); err == nil {
				t.Fatal("environment override accepted")
			}
		})
	}
}

func TestConflictBetweenFetchAndPush(t *testing.T) {
	d, work := local(t, true)
	var temp string
	r := d.opt.git
	err := r.withSession(t.Context(), func(s *gitSession) error {
		temp = s.dir
		if _, err := os.Stat(filepath.Join(s.dir, appFile)); !os.IsNotExist(err) {
			t.Fatal("unexpected working tree")
		}
		put(t, work, "README.md", []byte("concurrent change\n"))
		git(t, work, "add", "README.md")
		git(t, work, "commit", "-m", "Concurrent change")
		git(t, work, "push", r.local, "main")
		edit := editRequest{s.head, appFile, strings.Replace(git(t, r.local, "show", "main:"+appFile), "Example", "Edited", 1) + "\n", "Reviewed edit"}
		_, err := s.publish(t.Context(), edit)
		return err
	})
	if !errors.Is(err, errConflict) {
		t.Fatalf("expected stale head, got %v", err)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatal("temporary Git state leaked")
	}
	if git(t, r.local, "log", "-1", "--format=%s") != "Concurrent change" {
		t.Fatal("overwrote concurrent update")
	}
}
