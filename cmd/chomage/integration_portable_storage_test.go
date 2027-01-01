package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestPortableStorageWizard(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	initial := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: storage.chomage.dev/v1
kind: StoragePool
metadata: {name: data, labels: {disk: ssd, zone: east}}
spec: {machine: beacon, system: {}}
---
apiVersion: storage.chomage.dev/v1
kind: StoragePool
metadata: {name: archive, labels: {disk: hdd}}
spec: {machine: beacon, readOnly: true}
---
apiVersion: storage.chomage.dev/v1
kind: LocalStorageClass
metadata: {name: local}
spec: {pool: data}
---
apiVersion: backup.chomage.dev/v1
kind: BackupRepository
metadata: {name: primary}
spec: {credentialRef: {name: bucket}}
`, testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(initial), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Inventory")
	check(t, err)
	const action = "storage portable-class add"
	reject := func(answers, want string) {
		t.Helper()
		var output strings.Builder
		if err := run(action, strings.NewReader(answers), &output); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: %s", err, output.String())
		}
	}
	reject("", "chomage add portable-storage")
	s := invoke(t, "add portable-storage", "2", "", "main", "y")
	pkg, err := s.Get(id("packages", "Package", "portable-storage"))
	check(t, err)
	if pkg.Spec()["chart"] != "portable-storage" || pkg.Spec()["digest"] != testDigest {
		t.Fatal(pkg)
	}
	reject("local\ndisk=ssd\n\nn\n", "LocalStorageClass")
	reject("fast\ndisk=ssd\nmissing\nn\n", "BackupRepository/missing")
	reject("fast\ndisk=hdd\n\nn\n", "writable StoragePool")
	reject("fast\ndisk=ssd,zone=west\n\nn\n", "writable StoragePool")
	reject("fast\ndisk=hdd,disk=ssd\n", "distinct")
	invoke(t, action, "2", "fast", "disk=ssd", "", "n", "n")
	s = invoke(t, action, "3", "fast", "disk=ssd,zone=east", "", "", "y")
	class, err := s.Get(id("storage", "PortableStorageClass", "fast"))
	check(t, err)
	fields := class.Spec()
	if fields["reattachPolicy"] != nil || fields["backup"].(spec)["repository"] != "primary" || len(fields["poolSelector"].(spec)["matchLabels"].(spec)) != 2 {
		t.Fatal(fields)
	}
	s = invoke(t, "add portable-storage", "4", "mobile", "disk=ssd", "primary", "y", "y")
	class, err = s.Get(id("storage", "PortableStorageClass", "mobile"))
	check(t, err)
	if class.Spec()["reattachPolicy"] != "Optimistic" {
		t.Fatal(class)
	}
	check(t, doctorPortableStorage(&wizard{Session: s}))
}
