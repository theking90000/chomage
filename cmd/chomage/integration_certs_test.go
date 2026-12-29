package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/packages/git/editor"
)

func TestCertsIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf("apiVersion: packages.chomage.dev/v1\nkind: Repository\nmetadata: {name: official}\nspec: {url: %q}\n", testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	for _, input := range []string{"\nmain\n", "\nmain\ninvalid\n\n", "\nmain\nadmin@example.com\nhttp://acme.example.org\n"} {
		var out bytes.Buffer
		if err := run("add certs", strings.NewReader(input), &out); err == nil {
			t.Fatal(out.String())
		}
	}
	invoke(t, "add certs", "1", "", "main", "admin@example.com", "", "n")
	s := invoke(t, "add certs", "2", "", "main", "admin@example.com", "", "y")
	check(t, doctorCerts(&wizard{Session: s}))
	pkg, err := s.Get(id("packages", "Package", "certs"))
	check(t, err)
	if _, ok := pkg.Spec()["values"].(spec)["server"]; ok {
		t.Fatal("unexpected override")
	}
	var out bytes.Buffer
	if err := run("add certs", strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	_, err = cleanHead()
	check(t, err)
}

func TestDoctorCertsSecretConflict(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	const declarations = `apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: certs}
spec: {chart: certs, values: {email: admin@example.com}}
---
apiVersion: dns.chomage.dev/v1
kind: Domain
metadata: {name: example.com}
spec: {provider: cloudflare, credentials: dns}
---
apiVersion: certs.chomage.dev/v1
kind: Certificate
metadata: {name: one, namespace: prod}
spec: {secretName: tls, dnsNames: [one.example.com]}
---
apiVersion: certs.chomage.dev/v1
kind: Certificate
metadata: {name: two, namespace: %s}
spec: {secretName: tls, dnsNames: [two.example.com]}
`
	for _, ns := range []string{"dev", "prod"} {
		check(t, os.WriteFile("certs.yaml", []byte(fmt.Sprintf(declarations, ns)), 0600))
		_, err = git(nil, "add", "certs.yaml")
		check(t, err)
		_, err = git(nil, "commit", "-m", ns)
		check(t, err)
		head, err := cleanHead()
		check(t, err)
		s, err := editor.Open(".", head)
		check(t, err)
		err = doctorCerts(&wizard{Session: s})
		if ns == "dev" {
			check(t, err)
		} else if err == nil || !strings.Contains(err.Error(), "SecretConflict: Secret prod/tls") {
			t.Fatal(err)
		}
	}
}
