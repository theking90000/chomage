package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestStoragePoolWizard(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	check(t, os.WriteFile("beacon.yaml", []byte("apiVersion: chomage.dev/v1\nkind: Machine\nmetadata: {name: beacon}\nspec: {}\n"), 0600))
	_, err = git(nil, "add", "beacon.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Machine")
	check(t, err)
	const uuid = "12345678-1234-1234-1234-123456789abc"
	invoke(t, "storage pool add", "1", "beacon", "media", "existing", uuid, "yes", "n")
	s := invoke(t, "storage pool add", "2", "beacon", "media", "existing", strings.ToUpper(uuid), "y", "y")
	r, err := s.Get(id("storage", "StoragePool", "media"))
	check(t, err)
	if r.Spec()["machine"] != "beacon" || r.Spec()["existing"].(spec)["partitionUUID"] != uuid || r.Spec()["readOnly"] != true {
		t.Fatal(r)
	}
	s = invoke(t, "storage pool add", "3", "beacon", "data", "system", "y")
	r, err = s.Get(id("storage", "StoragePool", "data"))
	check(t, err)
	if options, ok := r.Spec()["system"].(spec); !ok || len(options) != 0 || r.Spec()["existing"] != nil || r.Spec()["readOnly"] != nil {
		t.Fatal(r)
	}
	check(t, (&wizard{Session: s}).checkStoragePools())
	for input, want := range map[string]string{
		"beacon\n" + strings.Repeat("x", 35) + "\nsystem\n": "34 characters",
		"beacon\ndata2\nunknown\n":                          "choose system",
		"missing\n":                                         "existing Machine",
		"beacon\nbad.name\n":                                "DNS label",
		"beacon\nfirst\nexisting\n/dev/sda1\n":              "invalid partition UUID",
		"beacon\nother\nexisting\n" + uuid + "\nn\n":        "same partition",
	} {
		var out bytes.Buffer
		if err := run("storage pool add", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: %s", err, out.String())
		}
	}
	w := &wizard{Session: s}
	bad := id("storage", "StoragePool", "invalid")
	for _, invalid := range []spec{
		{"machine": "beacon"},
		{"machine": "beacon", "system": spec{}, "existing": spec{"partitionUUID": uuid}},
		{"machine": "beacon", "system": spec{}, "readOnly": true},
	} {
		check(t, s.CreateFile(bad, invalid, "storage"))
		if err := w.checkStoragePools(); err == nil {
			t.Fatalf("doctor accepted %+v", invalid)
		}
		check(t, s.Delete(bad))
	}
	_, err = cleanHead()
	check(t, err)
}
