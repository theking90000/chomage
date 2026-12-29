package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestDNSIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	initial := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: example-dns}
spec: {encrypted: ZmFrZQ==}
`, testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(initial), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	invoke(t, "add dns", "1", "", "main", "example-dns", "n", "n")
	invoke(t, "add dns", "2", "", "main", "example-dns", "n", "y")
	invoke(t, "add dns", "3", "domain", "example.com", "ovh", "example-dns", "y")
	s := invoke(t, "add dns", "4", "binding", "verification", "example.com", "txt", "verify", "y")
	check(t, doctorDNS(&wizard{Session: s}))
	_, err = s.Get(id("dns", "DNSBinding", "verification"))
	check(t, err)
	for input, want := range map[string]string{
		"binding\nverification\nexample.com\ntxt\nverify\n": "already exists",
		"binding\nother\nexample.org\ntxt\nverify\n":        "no Domain",
		"domain\nexample.org\novh\nunknown\n":               "allow Credential",
	} {
		var out bytes.Buffer
		if err := run("add dns", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err, out.String())
		}
	}
	_, err = cleanHead()
	check(t, err)
}
