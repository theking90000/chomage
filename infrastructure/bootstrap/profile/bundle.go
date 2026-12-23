package profile

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"filippo.io/age"
	"fmt"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/integrations/recovery"
	"golang.org/x/crypto/ssh"
)

var errOwner = errors.New("credentials do not match the declared instance, repository or assigned roles")

func matchHost(host string, data []byte) bool {
	fields := strings.Fields(string(data))
	if len(fields) != 3 || fields[0] != host || fields[1] != ssh.KeyAlgoED25519 {
		return false
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.Join(fields[1:], " ")))
	return err == nil && key.Type() == ssh.KeyAlgoED25519 && (host != "github.com" || ssh.FingerprintSHA256(key) == "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU")
}

const github = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"

func wipe(files map[string][]byte) {
	for _, b := range files {
		clear(b)
	}
}

type InitialKeys struct {
	HostKey string
}

func sshRoles() map[string]string {
	roles := map[string]string{"machine": "ssh", "git-bootstrap": "git-bootstrap", "git-reader": "git-reader"}
	if distribution.Includes("editor") {
		roles["git-writer"] = "git-writer"
	}
	return roles
}

// OpenSSH's native private key comment binds a Git role to this instance.
// It is encrypted with the key and never appears in the public instructions.
func sshComment(c instance.Config, role string) string {
	return "chomage " + c.Cluster.Name + " " + c.GitOps.Repository + " " + role
}

func sshKey(c instance.Config, role string) ([]byte, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	defer clear(private)
	block, err := ssh.MarshalPrivateKey(private, sshComment(c, role))
	if err != nil {
		return nil, errOwner
	}
	defer clear(block.Bytes)
	return pem.EncodeToMemory(block), nil
}

func seal(typ string, raw []byte, recipients ...age.Recipient) (coreapi.Key, error) {
	data, err := recovery.Encrypt(raw, recipients...)
	if err != nil {
		return coreapi.Key{}, err
	}
	return coreapi.Key{Type: typ, Encrypted: base64.StdEncoding.EncodeToString(data)}, nil
}

func decrypt(k coreapi.Key, id age.Identity, count int) ([]byte, error) {
	data, err := k.Ciphertext()
	if err != nil {
		return nil, err
	}
	return recovery.Decrypt(data, id, count)
}

func openIdentity(k coreapi.Key, id age.Identity) (*age.X25519Identity, error) {
	raw, err := decrypt(k, id, 1)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	key, err := age.ParseX25519Identity(string(raw))
	if err != nil || k.Type != "age" {
		return nil, errOwner
	}
	return key, nil
}

func New(ctx context.Context, c instance.Config, auth InitialKeys) (*Session, coreapi.KeySet, error) {
	if c.GitOps == nil || !coreapi.Name(c.Cluster.Name) || c.Cluster.Trust != (instance.Trust{}) {
		return nil, nil, errOwner
	}
	pass, err := password(true)
	if err != nil {
		return nil, nil, err
	}
	passwordKey, _, err := recovery.Passphrase(pass)
	clear(pass)
	if err != nil {
		return nil, nil, err
	}
	master, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, nil, err
	}
	operator, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, nil, err
	}
	ring := coreapi.KeySet{}
	ring["master"], err = seal("age", []byte(master.String()), passwordKey)
	if err != nil {
		return nil, nil, err
	}
	ring["operator"], err = seal("age", []byte(operator.String()), master.Recipient())
	if err != nil {
		return nil, nil, err
	}
	host := []byte(github)
	if auth.HostKey != "" {
		host = []byte(c.GitOps.Host() + " " + auth.HostKey + "\n")
	}
	if !matchHost(c.GitOps.Host(), host) {
		return nil, nil, errors.New("invalid or untrusted Git host key")
	}
	ring["git-host"], err = seal("known-hosts", host, master.Recipient())
	if err != nil {
		return nil, nil, err
	}
	for role := range sshRoles() {
		key, err := sshKey(c, role)
		if err != nil {
			return nil, nil, err
		}
		recipients := []age.Recipient{master.Recipient()}
		if role == "git-reader" {
			recipients = append(recipients, operator.Recipient())
		}
		ring[role], err = seal("ssh", key, recipients...)
		clear(key)
		if err != nil {
			return nil, nil, err
		}
	}
	ring["recovery-wireguard"], err = wireKey(master.Recipient())
	if err != nil {
		return nil, nil, err
	}
	raw, err := talosconfig.NewSecrets(ctx, c.Cluster.Talos)
	if err != nil {
		return nil, nil, err
	}
	parts, err := talosconfig.SplitSecrets(raw)
	clear(raw)
	if err != nil {
		return nil, nil, err
	}
	defer wipe(parts)
	for name, value := range parts {
		ring[name], err = seal("talos", value, master.Recipient())
		if err != nil {
			return nil, nil, err
		}
	}
	s, err := unlock(c, ring, master)
	return s, ring, err
}

func unlock(c instance.Config, ring coreapi.KeySet, master *age.X25519Identity) (*Session, error) {
	if c.GitOps == nil || c.Cluster.Trust != (instance.Trust{}) || c.Tunnel != nil {
		return nil, errOwner
	}
	operator, err := openIdentity(ring["operator"], master)
	if err != nil || master.Recipient().String() == operator.Recipient().String() {
		return nil, errOwner
	}
	s := &Session{master: master, operator: operator, desired: &c, ring: ring, files: map[string][]byte{}, wire: map[string][]byte{}, public: map[string]string{}}
	if err = s.read(c); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) read(c instance.Config) error {
	parts := map[string][]byte{}
	defer wipe(parts)
	seen := map[string]bool{}
	roles := sshRoles()
	for name, k := range s.ring {
		if name == "master" || name == "operator" {
			continue
		}
		// Preserve a previous editor's encrypted Key without unlocking it.
		if name == "git-writer" && k.Type == "ssh" && roles[name] == "" {
			continue
		}
		if k.Type == "opaque" {
			// Verify at unlock, without retaining any bytes for runtime use.
			value, err := s.openOpaque(name)
			clear(value)
			if err != nil {
				return fmt.Errorf("cannot verify opaque Key/%s", name)
			}
			continue
		}
		shared := name == "git-reader" || k.Type == "registry" || k.Type == "wireguard" && name != "recovery-wireguard"
		count := 1
		if shared {
			count = 2
		}
		raw, err := decrypt(k, s.master, count)
		if err != nil {
			return fmt.Errorf("cannot unlock Key %s for the expected recipients", name)
		}
		if shared {
			other, e := decrypt(k, s.operator, count)
			same := e == nil && bytes.Equal(other, raw)
			clear(other)
			if !same {
				clear(raw)
				return errOwner
			}
		}
		switch k.Type {
		case "ssh":
			file, ok := roles[name]
			key, e := ssh.ParsePrivateKey(raw)
			block, _ := pem.Decode(raw)
			if !ok || e != nil || key.PublicKey().Type() != ssh.KeyAlgoED25519 || block == nil || !bytes.Contains(block.Bytes, []byte(sshComment(c, name))) {
				clear(raw)
				return errOwner
			}
			clear(block.Bytes)
			s.files[file] = raw
			pub := key.PublicKey()
			s.public[name] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
			if seen[ssh.FingerprintSHA256(pub)] {
				return errOwner
			}
			seen[ssh.FingerprintSHA256(pub)] = true
		case "registry":
			if !validLogin(c, name, raw) {
				clear(raw)
				return errors.New("registry Key does not match the authorized registry host")
			}
			s.files["registry/"+name] = raw
		case "known-hosts":
			if name != "git-host" || !matchHost(c.GitOps.Host(), raw) {
				clear(raw)
				return errOwner
			}
			s.files["known_hosts"] = raw
		case "wireguard":
			if err := s.addWire(name, raw, seen); err != nil {
				clear(raw)
				return err
			}
		case "talos":
			parts[name] = raw
		default:
			clear(raw)
			return errOwner
		}
	}
	for name, file := range roles {
		if s.files[file] == nil {
			return fmt.Errorf("this distribution requires SSH Key/%s", name)
		}
	}
	if s.files["known_hosts"] == nil || s.wire["recovery-wireguard"] == nil {
		return errOwner
	}
	raw, err := talosconfig.JoinSecrets(parts, seen)
	if err != nil {
		return err
	}
	s.files["talos-secrets.yaml"] = raw
	return nil
}
