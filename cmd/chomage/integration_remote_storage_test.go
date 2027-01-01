package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/remote-storage/config"
)

func TestRemoteStorageWizard(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: cloud}
spec: {encrypted: ZGF0YQ==}
`, testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository and credential")
	check(t, err)
	s := invoke(t, "add remote-storage", "2", "", "main", "n", "y")
	pkg, err := s.Get(id("packages", "Package", "remote-storage"))
	check(t, err)
	if pkg.Spec()["digest"] != testDigest {
		t.Fatal(pkg)
	}
	invoke(t, "add remote-storage", "2", "store", "n", "cloud", "bucket", "n", "n")
	invoke(t, "add remote-storage", "3", "store", "n", "cloud", "bucket", "n", "y")
	invoke(t, "add remote-storage", "4", "n", "", "media", "bucket/media", "Shared", "", "y")
	s = invoke(t, "add remote-storage", "5", "n", "store", "archive", "bucket/archive", "", "", "y")
	for name, policy := range map[string]string{"media": "Shared", "archive": "PerClaim"} {
		item, err := s.Get(id("storage", "RemoteStorageClass", name))
		check(t, err)
		if item.Spec()["pathPolicy"] != policy || item.Spec()["remoteRef"].(spec)["name"] != "store" {
			t.Fatal(item)
		}
	}
	check(t, doctorRemoteStorage(&wizard{Session: s}))
	for input, want := range map[string]string{
		"y\nstore\n":                           "already exists",
		"y\nother\nn\nmissing\n":               "unknown Credential",
		"n\nother\n":                           "select an existing RcloneRemote",
		"n\nstore\ntest\n../bad\nShared\n\n":   "basePath",
		"n\nstore\ntest\nmedia\nwrong\n\n":     "pathPolicy",
		"n\nstore\ntest\nmedia\nShared\nbad\n": "cacheMode",
	} {
		var out bytes.Buffer
		if err := run("add remote-storage", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err, out.String())
		}
		_, err := cleanHead()
		check(t, err)
	}
}

func TestRemoteStorageSingleCommit(t *testing.T) {
	repo(t)
	const pass = "test-password"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	file := filepath.Join(t.TempDir(), "rclone.conf")
	const data = "[first]\ntype = sftp\n\n[store]\ntype = s3\nsecret_access_key = test-password\n"
	start := []string{"", testRegistry(t), "main", "y", "cloud", "", file}
	check(t, os.WriteFile(file, []byte("[store]\ntest-password\n"), 0600))
	var output bytes.Buffer
	err := run("add remote-storage", strings.NewReader(strings.Join(start, "\n")+"\n"), &output)
	if err == nil || !strings.Contains(err.Error(), "unencrypted rclone.conf") || strings.Contains(output.String()+err.Error(), pass) {
		t.Fatal("expected a safe error for malformed rclone.conf")
	}
	check(t, os.WriteFile(file, []byte(data), 0600))
	first := append(start, "y", "store", pass, "y", "media", "bucket/media", "Shared", "writes")
	invoke(t, "add remote-storage", "2", append(first, "n")...)
	status, err := git(nil, "status", "--porcelain")
	check(t, err)
	if status != "" {
		t.Fatal("cancelled setup changed checkout", status)
	}
	s := invoke(t, "add remote-storage", "3", append(first, "y")...)
	check(t, doctorRemoteStorage(&wizard{Session: s}))
	remote, err := s.Get(id("storage", "RcloneRemote", "cloud"))
	check(t, err)
	if remote.Spec()["credentialRef"].(spec)["name"] != "rclone-cloud" || remote.Spec()["remote"] != "store" {
		t.Fatal(remote)
	}
	class, err := s.Get(id("storage", "RemoteStorageClass", "media"))
	check(t, err)
	if class.Spec()["cacheMode"] != "writes" || class.Spec()["pathPolicy"] != "Shared" || class.Spec()["remoteRef"].(spec)["name"] != "cloud" {
		t.Fatal(class)
	}
	w := unlocked(t, s, pass)
	op, err := w.decrypt("rclone-cloud", w.op)
	check(t, err)
	personal, err := w.decrypt("rclone-cloud", w.personal)
	check(t, err)
	if string(op) != data || !bytes.Equal(personal, op) {
		t.Fatal("rclone.conf did not round-trip")
	}
	history, err := git(nil, "log", "-p", "--all")
	check(t, err)
	if strings.Contains(history, pass) {
		t.Fatal("plaintext in Git")
	}
	// A second section of the same encrypted file requires no identity unlock.
	invoke(t, "add remote-storage", "4", "y", "other", "n", "rclone-cloud", "first", "y", "docs", "documents", "", "", "y")
}

func TestRemoteStorageInvalidSections(t *testing.T) {
	for _, data := range []string{"[store]\ntest-password\n", "RCLONE_ENCRYPT_V0:\ntest-password", "[bad:name]\ntype = s3\n", "[store]\nkey = test-password\n"} {
		if _, sections := config.Sections([]byte(data)); len(sections) != 0 {
			t.Fatal("accepted invalid configuration")
		}
	}
}

func TestDoctorStorageClassNames(t *testing.T) {
	repo(t)
	invoke(t, "init", "2", "", "", "test-password", "test-password", "", "n", "n", "y")
	s := invoke(t, "add remote-storage", "3", "", testRegistry(t), "main", "n", "y")
	w := wizard{Session: s}
	for _, kind := range []string{"LocalStorageClass", "PortableStorageClass", "RemoteStorageClass"} {
		check(t, s.CreateFile(id("storage", kind, strings.ToLower(kind)), spec{"pool": "test"}, "classes"))
	}
	check(t, w.checkStorageClassNames())
	for _, kind := range []string{"LocalStorageClass", "PortableStorageClass", "RemoteStorageClass"} {
		check(t, s.CreateFile(id("storage", kind, "media"), spec{"pool": "test"}, "classes"))
	}
	err := w.checkStorageClassNames()
	for _, want := range []string{"StorageClass/media", "LocalStorageClass", "PortableStorageClass", "RemoteStorageClass"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
}

func TestRemoteStorageIdentityCredentials(t *testing.T) {
	repo(t)
	invoke(t, "init", "2", "", "", "test-password", "test-password", "", "n", "n", "y")
	s := invoke(t, "add remote-storage", "3", "", testRegistry(t), "main", "n", "y")
	check(t, s.CreateFile(id("packages", "Package", "chomage-operator"), spec{"values": spec{"identity": spec{"credential": "custom-key"}}}, "operator"))
	check(t, s.CreateFile(id("credentials", "Credential", "custom-key"), spec{"encrypted": "ZGF0YQ=="}, "cred"))
	check(t, s.CreateFile(id("credentials", "Credential", "available"), spec{"encrypted": "ZGF0YQ=="}, "cred"))
	for _, key := range []string{"prod-operator", "custom-key", "prod-kubernetes", "prod-trust", "workstation-wireguard"} {
		var out bytes.Buffer
		w := wizard{Session: s, in: bufio.NewReader(strings.NewReader("cloud\nn\n" + key + "\n")), out: &out}
		if err := addRemoteStorage(&w); err == nil || !strings.Contains(err.Error(), "unknown Credential") {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), key) || !strings.Contains(out.String(), "cannot verify") {
			t.Fatal(out.String())
		}
	}
	check(t, s.CreateFile(id("storage", "RcloneRemote", "cloud"), spec{"remote": "store", "credentialRef": spec{"name": "prod-operator"}}, "remote"))
	if err := doctorRemoteStorage(&wizard{Session: s}); err == nil || !strings.Contains(err.Error(), "reserved for") {
		t.Fatal(err)
	}
}
