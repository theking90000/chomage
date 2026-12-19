package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/theking90000/chomage/configuration/intent"
)

func TestProtectedBoundaries(t *testing.T) {
	files := sample(t)
	s, err := readSnapshot(files)
	if err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("a", 64)
	for _, tc := range []struct{ name, from, to string }{
		{siteFile, "workshop", "replacement"}, {siteFile, pin, strings.Repeat("c", 64)},
		{siteFile, "git.example.invalid", "unreviewed.invalid"}, {siteFile, "syncNamespace: sync", "syncNamespace: hijack"},
		{siteFile, "v1.14.8", "v1.14.9"}, {siteFile, "59e927e5", "99e927e5"},
		{siteFile, "registry.example.invalid", "another.invalid"},
		{dashboardFile, "team/widget", "team/other"}, {dashboardFile, "1.0.0", "1.0.1"},
		{dashboardFile, "package: dashboard", "package: other"}, {appFile, "name: welcome", "name: other"},
	} {
		body := string(s.files[tc.name])
		changed := strings.Replace(body, tc.from, tc.to, 1)
		if changed == body {
			t.Fatalf("fixture missing %q", tc.from)
		}
		if err := s.validate(editRequest{Path: tc.name, Content: changed}, true); !errors.Is(err, errLocked) {
			t.Errorf("unprotected %s: %v", tc.from, err)
		}
	}
	if err = s.validate(editRequest{Path: "another.yaml", Content: strings.Replace(string(files[dashboardFile]), "name: widget", "name: other", 1)}, true); err == nil {
		t.Fatal("cloned an application with privileged settings")
	}
	if err = s.validate(editRequest{Path: "new.yaml", Content: strings.ReplaceAll(strings.Replace(string(files[appFile]), "name: welcome", "name: other", 1), "package: http", "package: foreign")}, true); err == nil {
		t.Fatal("created an application with an unapproved package")
	}
}

func TestTunnelRetainsAuthorityInMixedStream(t *testing.T) {
	files := sample(t)
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := string(files[appFile]) + "---\n" + `apiVersion: chomage.dev/v1
kind: Tunnel
metadata: {name: backbone}
spec:
  hub: beacon
  endpoint: 192.0.2.99:51820
  subnet: 10.68.0.0/24
  peers:
    beacon:
      address: 10.68.0.1
      publicKey: ` + base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()) + "\n"
	files[appFile] = []byte(body)
	s, err := readSnapshot(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.validate(editRequest{Path: appFile, Content: strings.Replace(body, "Example", "Another message", 1)}, true); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{{"192.0.2.99", "192.0.2.98"}, {"10.68.0.1", "10.68.0.2"}, {"backbone", "renamed"}} {
		if err := s.validate(editRequest{Path: appFile, Content: strings.Replace(body, change[0], change[1], 1)}, true); !errors.Is(err, errLocked) {
			t.Fatal("allowed network change", err)
		}
	}
}

func TestApplicationPublicValues(t *testing.T) {
	public, err := os.ReadFile("../examples/console.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files := sample(t)
	files[dashboardFile] = public
	s, err := readSnapshot(files)
	if err != nil || s.files[dashboardFile] == nil {
		t.Fatal("public dashboard values not recognized")
	}
	if _, ok := s.templates["console"]; ok {
		t.Fatal("privileged applications must not be copied as templates")
	}
	for _, change := range [][2]string{
		{"access: read", "access: write"},
		{strings.Repeat("a", 64), strings.Repeat("c", 64)},
		{strings.Repeat("b", 64), strings.Repeat("d", 64)},
		{"version: 1.0.0", "version: 1.0.1"},
	} {
		next := strings.Replace(string(public), change[0], change[1], 1)
		if err := s.validate(editRequest{Path: dashboardFile, Content: next}, true); !errors.Is(err, errLocked) {
			t.Fatalf("permitted a protected application change: %v", err)
		}
	}
	if err := s.validate(editRequest{Path: dashboardFile, Content: strings.Replace(string(public), "kind: RepositoryApplication", "kind: Application", 1)}, true); !errors.Is(err, errDocument) {
		t.Fatal("accepted repository access on an ordinary application", err)
	}
	if err := s.validate(editRequest{Path: dashboardFile, Content: strings.Replace(string(public), "memory: 32Mi", "memory: 48Mi", 1)}, true); err != nil {
		t.Fatal("resource changes should remain editable", err)
	}
	for _, field := range []string{
		"git: {writerSecret: unauthorized}",
		"git: {readerSecret: different-identity}",
		"binding: another-namespace/chomage",
	} {
		changed := strings.Replace(string(public), "  values:\n", "  values:\n    "+field+"\n", 1)
		if err := s.validate(editRequest{Path: dashboardFile, Content: changed}, true); !errors.Is(err, errLocked) {
			t.Fatalf("unprotected chart setting %s: %v", field, err)
		}
	}
	changed := strings.Replace(string(public), "registry.example.invalid", "elsewhere.invalid", 1)
	if err := s.validate(editRequest{Path: dashboardFile, Content: changed}, true); !errors.Is(err, errLocked) {
		t.Fatal("unprotected chart image repository", err)
	}
	for _, data := range []string{
		"kind: Secret", "token: hidden", "apiVersion: example/v1", "unknown: value",
		"replicas: 2\n---\nkind: Secret", "replicas: 1\nreplicas: 2", "replicas: &a 1",
		"replicas: !!int 1", "replicas: 1\n# password: hidden", "replicas: 1\n# -----BEGIN PRIVATE KEY-----",
		"image: registry.invalid/team/app:latest", "image: {repository: registry.invalid/app, tag: v1.2.3}",
		"resources: {limits: {memory: 1Mi}, requests: {memory: 2Mi}}",
		"resources: {requests: {cpu: unlimited}}", "image: {pullSecrets: [{name: bad}]}",
		"serviceAccount: admin", "securityContext: {privileged: true}", "resources.requests.cpu: 10m",
	} {
		body := "apiVersion: chomage.dev/v1\nkind: Application\nmetadata: {name: x}\nspec:\n  package: http\n  version: 1.0.0\n  values:\n    " + strings.ReplaceAll(data, "\n", "\n    ") + "\n"
		if _, ok := publicDocuments([]byte(body)); ok {
			t.Errorf("unsafe public values accepted: %s", data)
		}
	}
}

func TestPublicFileScopeAndSizes(t *testing.T) {
	for _, path := range []string{"../x.yaml", "/x.yaml", "folder/../foo.yaml", "kustomization.yaml", "a/kustomization.yaml",
		".github/workflows/test.yaml", "recovery/instance.age", ".git/config", "app.yml", "a//app.yaml", "a\\b.yaml", "x:y.yaml", "x\ny.yaml"} {
		edit := editRequest{strings.Repeat("a", 40), path, "replicas: 1", "update"}
		if edit.valid(true) {
			t.Errorf("accepted %q", path)
		}
	}
	for _, content := range []string{"# token=private", "message: Bearer abc", "-----BEGIN OPENSSH PRIVATE KEY-----", "https://user:pass@example.invalid/path", "AGE-SECRET-KEY-TEST", "github_pat_example", "ENC[AES256_GCM,data:...]", strings.Repeat("a", intent.MaxDocument+1)} {
		if publicText([]byte(content)) {
			t.Fatal("accepted protected input")
		}
	}
	header := func(mode, path string, size int) []byte {
		return fmt.Appendf(nil, "%s blob %s %d\t%s\x00", mode, strings.Repeat("b", 40), size, path)
	}
	for _, raw := range [][]byte{
		header("120000", appFile, 18), header("100755", siteFile, 5),
		header("100644", siteFile, intent.MaxResourceFile+1),
		header("100644", "unrelated", maxRepoBytes+1), bytes.Repeat(header("100644", "ignore", 1), maxEntries+1),
		[]byte("160000 commit 00 -\tmodule\x00"), []byte("malformed"),
	} {
		if _, e := treeEntries(raw); e == nil {
			t.Error("accepted a malformed or oversized tree")
		}
	}
}

func TestRejectedPayloadsAreNotEchoed(t *testing.T) {
	d, _ := local(t, true)
	v := stateFor(t, d)
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{siteFile, "apiVersion: nope\nunrecognized: " + hidden, 422},
		{siteFile, "# password: " + hidden, 400},
		{appFile, "kind: Application\nspec: {name: " + hidden + "}", 422},
		{dashboardFile, "unknown: " + hidden, 422},
		{"../private/machine.yaml", hidden, 400},
	} {
		submit(t, d, "commit", editRequest{v.Revision, tc.path, tc.body, "Test rejected edit"}, tc.status)
	}
	if git(t, d.opt.git.local, "rev-parse", "main") != v.Revision {
		t.Fatal("rejected update committed")
	}
}

func keyring(t *testing.T) []byte {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	w, err := age.Encrypt(&data, id.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write(bytes.Repeat([]byte(hidden), 8)); err != nil || w.Close() != nil {
		t.Fatal("synthetic encryption")
	}
	encrypted := base64.StdEncoding.EncodeToString(data.Bytes())
	k := intent.KeySet{
		"master":     {Type: "age", Encrypted: encrypted},
		"operator":   {Type: "age", Encrypted: encrypted},
		"machine":    {Type: "ssh", Encrypted: encrypted},
		"git-reader": {Type: "ssh", Encrypted: encrypted},
		"git-writer": {Type: "ssh", Encrypted: encrypted},
	}
	out := intent.Files{}
	if err := out.PutKeys(k); err != nil {
		t.Fatal(err)
	}
	return out[intent.KeysFile]
}

func TestMixedKeyringNeverLeavesGit(t *testing.T) {
	d, work := local(t, true)
	secret := keyring(t)
	site := string(sample(t)[siteFile])
	cluster, _, _ := strings.Cut(site, "  trust:")
	_, machine, _ := strings.Cut(site, "---\n")
	mixed := cluster + "---\n" + strings.Replace(machine, "  role: controlplane\n", "", 1) + "---\n" + `apiVersion: chomage.dev/v1
kind: ClusterMember
metadata: {name: beacon-workshop}
spec: {cluster: workshop, machine: beacon, role: controlplane}
---
` + string(secret)
	put(t, work, siteFile, []byte(mixed))
	put(t, work, "some other name.yaml", []byte("apiVersion: chomage.dev/v1\nkind: Application\nmetadata: {name: unknown}\nspec: {package: custom, version: 1.0.0, values: {token: "+hidden+"}}\n"))
	git(t, work, "add", "--all")
	git(t, work, "commit", "-m", "Test a mixed resource stream")
	git(t, work, "push", d.opt.git.local, "main")
	data := response(t, d, request("GET", "/api/state", "", nil), 200)
	for _, private := range []string{"kind: Key", "publicKey", "PUBLIC KEY", "ssh-ed25519", "ENCRYPTED FILE", "encrypted:", siteFile, "some other name.yaml"} {
		if bytes.Contains(data, []byte(private)) {
			t.Fatal("protected stream leaked to the browser")
		}
	}
	state := stateFor(t, d)
	if len(state.Files) != 2 || state.Cluster["source"] != "" || state.Machines[0].Source != "" {
		t.Fatal("mixed stream exposed as editable")
	}
	copy := strings.Replace(string(sample(t)[appFile]), "name: welcome", "name: another", 1)
	submit(t, d, "commit", editRequest{state.Revision, siteFile, copy, "Replace hidden stream"}, 422)
	submit(t, d, "commit", editRequest{state.Revision, "some other name.yaml", copy, "Replace unknown stream"}, 422)
	submit(t, d, "commit", editRequest{state.Revision, "new.yaml", string(secret), "Publish protected content"}, 400)
	submit(t, d, "commit", editRequest{state.Revision, appFile, strings.Replace(string(sample(t)[appFile]), "Example", "Updated", 1), "Update a separate public resource"}, 200)
	if git(t, d.opt.git.local, "show", "main:"+siteFile) != strings.TrimSpace(mixed) {
		t.Fatal("mixed keyring stream changed")
	}
}

func TestMultipleResourcesAtArbitraryPaths(t *testing.T) {
	d, work := local(t, true)
	all := sample(t)
	combined := string(all[appFile]) + "---\n" + string(all[dashboardFile])
	name := "anywhere/é #2, group.yaml"
	put(t, work, name, []byte(combined))
	for _, path := range []string{appFile, dashboardFile} {
		if err := os.Remove(work + "/" + path); err != nil {
			t.Fatal(err)
		}
	}
	git(t, work, "add", "--all")
	git(t, work, "commit", "-m", "Group both applications")
	git(t, work, "push", d.opt.git.local, "main")
	state := stateFor(t, d)
	if state.Applications[0].Source != name || state.Applications[1].Source != name || len(state.Files) != 2 || len(state.Files[0].Documents) != 2 {
		t.Fatal("file identity inferred from path")
	}
	submit(t, d, "commit", editRequest{state.Revision, name, string(all[appFile]), "Drop an existing document"}, 422)
	edited := strings.Replace(combined, "Example", "Comment and sibling retained", 1)
	submit(t, d, "commit", editRequest{state.Revision, name, edited, "Change one public field"}, 200)
	if git(t, d.opt.git.local, "show", "main:"+name) != strings.TrimSpace(edited) {
		t.Fatal("stream was not preserved")
	}
}

func TestUnsupportedDocumentKindsAndSecretVariants(t *testing.T) {
	for _, kind := range []string{"Key", "KeY", "Keyring", "KeYrInG", "Secret", "SecretList", "ConfigMap", "Kustomization", "HelmRelease"} {
		doc := []byte("apiVersion: chomage.dev/v1\nkind: " + kind + "\nmetadata: {name: x}\nspec: {field: hidden}\n")
		for _, stream := range [][]byte{doc, append(append(bytes.Clone(sample(t)[appFile]), []byte("---\n")...), doc...)} {
			if _, ok := publicDocuments(stream); ok {
				t.Fatal("unexpected public document kind")
			}
		}
	}
}
