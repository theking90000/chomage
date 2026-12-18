package recovery

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/theking90000/chomage/configuration/intent"
	"golang.org/x/crypto/ssh"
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

// After the source subtest ends only a bare Git repository, one offline key
// and expected digests survive into the second subtest.
func TestRecoveryFromIndependentGitClone(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "origin.git")
	key := filepath.Join(root, "offline.agekey")
	localGit(t, root, "init", "--bare", "-b", "main", repo)
	expected := make(map[string][sha256.Size]byte)
	var oldHome string
	if !t.Run("original", func(t *testing.T) {
		oldHome = t.TempDir()
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		block, err := ssh.MarshalPrivateKey(priv, "synthetic")
		must(t, err)
		machine, err := ssh.NewPublicKey(pub)
		must(t, err)
		sops, err := age.GenerateX25519Identity()
		must(t, err)
		files := map[string][]byte{
			"ssh": pem.EncodeToMemory(block), "ssh.pub": ssh.MarshalAuthorizedKey(machine),
			"sops.agekey": []byte(sops.String()), "talos-secrets.yaml": []byte(partExport),
			"authority.json": []byte(`{"instance":"test-lab"}`),
		}
		defer clearKeyParts(files)
		for _, name := range []string{"talosconfig", "kubeconfig"} {
			files[name] = make([]byte, 2048)
			rand.Read(files[name])
		}
		for name, data := range files {
			expected[name] = sha256.Sum256(data)
		}
		private, r, err := GenerateKey()
		must(t, err)
		defer clear(private)
		must(t, os.WriteFile(key, private, 0600))
		sealed, err := (*Vault)(nil).SealKeys("test-lab", files, r)
		must(t, err)
		localGit(t, oldHome, "init", "-b", "main", ".")
		dir := filepath.Join(oldHome, "keys")
		must(t, os.Mkdir(dir, 0700))
		public := map[string]string{"machine": strings.TrimSpace(string(files["ssh.pub"])), "sops": sops.Recipient().String()}
		for role, body := range sealed {
			var buf bytes.Buffer
			w := armor.NewWriter(&buf)
			_, err := w.Write(body)
			must(t, err)
			must(t, w.Close())
			resource := intent.Key{PublicKey: public[role], Encrypted: buf.String()}
			doc, err := intent.Encode(intent.NewResource("Key", role, resource))
			must(t, err)
			must(t, os.WriteFile(filepath.Join(dir, role+".yaml"), doc, 0600))
		}
		localGit(t, oldHome, "add", "keys")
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
		docs, err := intent.ReadFiles(filepath.Join(home, "instance"))
		must(t, err)
		keys, err := docs.Keys()
		must(t, err)
		sealed := make(map[string][]byte)
		for role, k := range keys {
			sealed[role], err = k.Ciphertext()
			must(t, err)
		}
		private, err := os.ReadFile(key)
		must(t, err)
		defer clear(private)
		id, err := Identity(private)
		must(t, err)
		files, _, err := OpenKeys("test-lab", sealed, id)
		must(t, err)
		defer clearKeyParts(files)
		if len(files) != len(expected) {
			t.Fatal("unexpected credential count")
		}
		for name, digest := range expected {
			if sha256.Sum256(files[name]) != digest {
				t.Fatal("restored credential differs from source")
			}
		}
		dest := filepath.Join(home, "profiles", "test-lab")
		clients := map[string][]byte{"talosconfig": files["talosconfig"], "kubeconfig": files["kubeconfig"]}
		must(t, Install(dest, clients))
		must(t, Install(dest, clients))
		for name := range clients {
			data, err := os.ReadFile(filepath.Join(dest, name))
			must(t, err)
			if sha256.Sum256(data) != expected[name] {
				t.Fatal("installed client differs from source")
			}
		}
		if os.Getenv("CHOMAGE_TEST_AGE_CLI") == "1" {
			checkAgeCLI(t, home, key, sealed, files)
		}
	})
}

func checkAgeCLI(t *testing.T, home, offline string, sealed, files map[string][]byte) {
	t.Helper()
	cmd := isolatedCommand(home, "age", "--decrypt", "-i", offline)
	cmd.Stdin = bytes.NewReader(sealed[recoveryKey])
	raw, err := cmd.Output()
	must(t, err)
	defer clear(raw)
	var m index
	must(t, json.Unmarshal(raw, &m))
	defer m.wipe()
	parts, err := splitKeys(files)
	must(t, err)
	defer clearKeyParts(parts)
	if m.Instance != "test-lab" || m.Version != indexVersion || len(m.Keys) != len(parts)-1 || !bytes.Equal(m.Trust, parts["trust"]) {
		t.Fatal("unexpected independent age output")
	}
	cipher := filepath.Join(home, "child.age")
	for name, entry := range m.Keys {
		must(t, os.WriteFile(cipher, sealed[name], 0600))
		cmd := isolatedCommand(home, "age", "--decrypt", "-i", "-", cipher)
		cmd.Stdin = bytes.NewReader(entry.Identity)
		plain, err := cmd.Output()
		must(t, err)
		if !bytes.Equal(plain, parts[name]) {
			t.Fatal("independent age decryption changed a credential")
		}
		clear(plain)
	}
}
