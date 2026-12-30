package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestBackupIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf("apiVersion: packages.chomage.dev/v1\nkind: Repository\nmetadata: {name: official}\nspec: {url: %q}\n", testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	invoke(t, "add backup", "1", "", "main", "n", "n")
	s := invoke(t, "add backup", "2", "", "main", "n", "y")
	pkg, err := s.Get(id("packages", "Package", "backup"))
	check(t, err)
	fields := pkg.Spec()
	if fields["chart"] != "backup" || fields["digest"] != testDigest || fields["values"] != nil || fields["repositoryRef"].(spec)["name"] != "official" {
		t.Fatal(fields)
	}
	check(t, doctorBackup(&wizard{Session: s}))
	for input, want := range map[string]string{
		"primary\ns3:https://example.org/b\nn\nn\nmissing\n":     "check Credential/missing",
		"primary\ns3:https://user:test-password@example.org/b\n": "expected an HTTPS",
		"primary\ns3:https://example.org/b\nn\ny\nnew\n":         "requires a Cluster",
	} {
		var out bytes.Buffer
		if err := run("add backup", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(out.String()+err.Error(), "test-password") {
			t.Fatal("unexpected wizard result for", want)
		}
	}
	_, err = cleanHead()
	check(t, err)
}

func TestBackupCredentialWizard(t *testing.T) {
	repo(t)
	const pass = "test-password"
	const endpoint = "s3:https://example.org/bucket/photos"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	registry := testRegistry(t)
	first := []string{"", registry, "main", "y", "", endpoint, "y", "y", "", "y", pass,
		"RESTIC_PASSWORD=test-password # raw", "AWS_ACCESS_KEY_ID=test-id", "AWS_SECRET_ACCESS_KEY=test-password==", "AWS_SESSION_TOKEN=token", "AWS_DEFAULT_REGION=eu-west-1", ""}
	invoke(t, "add backup", "2", append(first, "n")...)
	installed := invoke(t, "add backup", "3", append(first, "y")...)
	key := id("packages", "Package", "backup")
	before, err := installed.Get(key)
	check(t, err)
	invoke(t, "add backup", "4", "secondary", endpoint+"-2", "", "y", "another", "y", pass,
		`{`, `  "RESTIC_PASSWORD":"test-password # raw",`, `  "AWS_ACCESS_KEY_ID":"test-id",`, `  "AWS_SECRET_ACCESS_KEY":"test-password==",`, `  "AWS_SESSION_TOKEN":"token", "AWS_DEFAULT_REGION":"eu-west-1"`, `}`, "", "y")
	s := invoke(t, "add backup", "5", "third", endpoint+"-3", "n", "n", "backup-primary", "y")
	check(t, doctorBackup(&wizard{Session: s}))
	after, err := s.Get(key)
	check(t, err)
	if !reflect.DeepEqual(before.Spec(), after.Spec()) {
		t.Fatal("package changed")
	}
	for name, want := range map[string]string{"primary": "backup-primary", "secondary": "another", "third": "backup-primary"} {
		r, err := s.Get(id("backup", "BackupRepository", name))
		check(t, err)
		if enabled, _ := r.Spec()["initialize"].(bool); enabled != (name == "primary") {
			t.Fatalf("incorrect initialize setting for %s", name)
		}
		if r.Spec()["credentialRef"].(spec)["name"] != want {
			t.Fatal("incorrect credential reference", name)
		}
	}
	w := wizard{Session: s, in: bufio.NewReader(strings.NewReader(pass + "\n")), out: io.Discard}
	check(t, w.unlock())
	check(t, w.loadOperatorKey("prod"))
	want := map[string]string{"RESTIC_PASSWORD": "test-password # raw", "AWS_ACCESS_KEY_ID": "test-id", "AWS_SECRET_ACCESS_KEY": "test-password==", "AWS_SESSION_TOKEN": "token", "AWS_DEFAULT_REGION": "eu-west-1"}
	for _, name := range []string{"backup-primary", "another"} {
		raw, err := w.decrypt(name, w.op)
		check(t, err)
		personal, err := w.decrypt(name, w.personal)
		check(t, err)
		var got map[string]string
		if !bytes.Equal(raw, personal) || json.Unmarshal(raw, &got) != nil || !maps.Equal(got, want) {
			t.Fatal("unexpected encrypted payload")
		}
	}
	history, err := git(nil, "log", "-p", "--all")
	check(t, err)
	if strings.Contains(history, pass) {
		t.Fatal("plaintext in Git")
	}
	for _, input := range []string{"primary\n", "fourth\n" + endpoint + "\nn\ny\nanother\n"} {
		var out bytes.Buffer
		if err := run("add backup", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatal(err)
		}
	}
}

func TestBackupPasteErrorsArePrivate(t *testing.T) {
	const lines = "RESTIC_PASSWORD=private\nAWS_ACCESS_KEY_ID=id\nAWS_SECRET_ACCESS_KEY=abc\n"
	for _, input := range []string{"\n", "private\n\n", "RESTIC_PASSWORD=private\n\n", lines, lines + "PRIVATE=private\n\n", lines + "RESTIC_PASSWORD=private\n\n", lines + "AWS_SESSION_TOKEN=\x00private\n\n",
		`{"RESTIC_PASSWORD":"private","AWS_ACCESS_KEY_ID":"id","AWS_SECRET_ACCESS_KEY":"a","RESTIC_PASSWORD":"private"}` + "\n\n",
		`{"RESTIC_PASSWORD":"private","AWS_ACCESS_KEY_ID":"id","AWS_SECRET_ACCESS_KEY":123}` + "\n\n", "{private}\n\n"} {
		var out bytes.Buffer
		w := wizard{in: bufio.NewReader(strings.NewReader(input)), out: &out}
		data, err := backupAuth(&w)
		if err == nil || data != nil || strings.Contains(strings.ToLower(out.String()+err.Error()), "private") {
			t.Fatal("expected a safe validation error")
		}
	}
}
