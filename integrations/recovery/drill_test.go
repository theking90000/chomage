package recovery

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Use only disposable local repositories, a fresh home and explicit Git
// settings. No existing profile, SSH agent, Git remote or global hooks.
func isolatedCommand(home string, command string, args ...string) *exec.Cmd {
	cmd := exec.Command(command, args...)
	cmd.Dir = home
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=file",
	}
	return cmd
}

func localGit(t *testing.T, home string, args ...string) {
	t.Helper()
	cmd := isolatedCommand(home, "git", args...)
	if err := cmd.Run(); err != nil {
		t.Fatalf("isolated local git %s failed: %v", args[0], err)
	}
}

// After the source subtest ends, its home and all plaintext credentials have
// been removed. Only a bare Git repository, one offline key and expected
// digests survive into the second subtest.
func TestRecoveryFromIndependentGitClone(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "origin.git")
	key := filepath.Join(root, "offline.agekey")
	localGit(t, root, "init", "--bare", "-b", "main", repo)
	expected := make(map[string][sha256.Size]byte)
	var oldHome string
	if !t.Run("original", func(t *testing.T) {
		oldHome = t.TempDir()
		files := make(map[string][]byte)
		for _, name := range []string{"authority.json", "talosconfig", "talos-secrets.yaml", "kubeconfig", "flux", "ssh", "dashboard-writer", "sops.agekey"} {
			files[name] = make([]byte, 2048)
			rand.Read(files[name])
			expected[name] = sha256.Sum256(files[name])
		}
		private, r, err := GenerateKey()
		must(t, err)
		must(t, os.WriteFile(key, private, 0600))
		b, err := Seal("test-lab", files, r)
		must(t, err)
		localGit(t, oldHome, "init", "-b", "main", ".")
		must(t, os.WriteFile(filepath.Join(oldHome, "recovery.age"), b, 0600))
		localGit(t, oldHome, "add", "recovery.age")
		localGit(t, oldHome, "-c", "user.name=Recovery Test", "-c", "user.email=recovery@example.invalid",
			"commit", "-m", "Store synthetic encrypted credentials")
		localGit(t, oldHome, "push", repo, "main")
	}) {
		return
	}
	t.Run("replacement", func(t *testing.T) {
		if _, err := os.Stat(oldHome); !os.IsNotExist(err) {
			t.Fatal("original workspace still exists")
		}
		home := t.TempDir()
		localGit(t, home, "clone", "--no-local", "--no-hardlinks", repo, "instance")
		bundlePath := filepath.Join(home, "instance", "recovery.age")
		b, err := os.ReadFile(bundlePath)
		must(t, err)
		private, err := os.ReadFile(key)
		must(t, err)
		id, err := Identity(private)
		must(t, err)
		files, err := Open("test-lab", b, id)
		must(t, err)
		if len(files) != len(expected) {
			t.Fatal("unexpected credential count")
		}
		dest := filepath.Join(home, "profiles", "test-lab")
		must(t, Install(dest, files))
		must(t, Install(dest, files))
		for name, digest := range expected {
			data, err := os.ReadFile(filepath.Join(dest, name))
			must(t, err)
			if sha256.Sum256(data) != digest {
				t.Fatal("restored file differs from source")
			}
		}
		if os.Getenv("CHOMAGE_TEST_AGE_CLI") == "1" {
			// Optional independent check with an installed hybrid-capable age CLI.
			plain, err := isolatedCommand(home, "age", "--decrypt", "-i", key, bundlePath).Output()
			must(t, err)
			defer clear(plain)
			var env envelope
			must(t, json.Unmarshal(plain, &env))
			if env.Instance != "test-lab" || env.Version != format {
				t.Fatal("unexpected independent age output")
			}
			for name, digest := range expected {
				if sha256.Sum256(env.Files[name]) != digest {
					t.Fatal("independent age decryption changed a credential")
				}
			}
		}
	})
}
