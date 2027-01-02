package main

import (
	"fmt"
	"os"
	"testing"
)

func TestGrafanaGeneratedCredentials(t *testing.T) {
	repo(t)
	const pass = "test-password"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	invoke(t, "add operator", "3", pass, "", testRegistry(t), "main", "n", "y")
	s := invoke(t, "add grafana", "4", "", "main", "local", "", "", "", "y", pass, "y", "y")
	check(t, integrations["grafana"].Doctor(&wizard{Session: s}))
	pkg, err := s.Get(id("packages", "Package", "grafana"))
	check(t, err)
	v := pkg.Spec()["values"].(spec)
	if len(v) != 3 || v["storageClassName"] != "local" || v["credentialsRef"].(spec)["name"] != "grafana-encryption" || v["adminPasswordRef"].(spec)["name"] != "grafana-admin" {
		t.Fatal(v)
	}
	for _, name := range []string{"grafana-encryption", "grafana-admin"} {
		c, err := s.Get(id("credentials", "Credential", name))
		check(t, err)
		if encrypted, _ := c.Spec()["encrypted"].(string); encrypted == "" || len(c.Spec()) != 1 {
			t.Fatal("expected only ciphertext")
		}
	}
}

func TestGrafanaExistingCredentials(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	data := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
`, testRegistry(t))
	for _, name := range []string{"restored", "initial"} {
		data += fmt.Sprintf(`---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: %s}
spec: {encrypted: "example"}
`, name)
	}
	check(t, os.WriteFile("repo.yaml", []byte(data), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	s := invoke(t, "add grafana", "2", "", "main", "local", "g.example.org", "home", "restored", "y", "initial", "y")
	w := &wizard{Session: s}
	check(t, integrations["grafana"].Doctor(w))
	pkg, err := s.Get(id("packages", "Package", "grafana"))
	check(t, err)
	v := pkg.Spec()["values"].(spec)
	ingress := v["ingress"].(spec)
	if len(ingress) != 2 || ingress["domain"] != "g.example.org" || ingress["edge"] != "home" {
		t.Fatal(v)
	}
	if v["adminPasswordRef"].(spec)["name"] != "initial" {
		t.Fatal(v)
	}
	delete(v, "adminPasswordRef")
	check(t, checkGrafana(w, v, false))
	for _, bad := range []spec{{"domain": "*.example.org"}, {"domain": "https://g.example.org"}, {"enabled": "false"}} {
		v["ingress"] = bad
		if checkGrafana(w, v, false) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	delete(v, "ingress")
	if checkGrafana(w, v, false) == nil {
		t.Fatal("accepted a configuration with no login method")
	}
	for _, name := range []string{"", "restored", "missing"} {
		v["adminPasswordRef"] = spec{"name": name}
		if checkGrafana(w, v, false) == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestGrafanaSSOOnly(t *testing.T) {
	repo(t)
	const pass = "test-password"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	invoke(t, "add operator", "3", pass, "", testRegistry(t), "main", "n", "y")
	s := invoke(t, "add grafana", "4", "", "main", "local", "g.example.org", "", "", "n", "y", pass, "y")
	check(t, integrations["grafana"].Doctor(&wizard{Session: s}))
	pkg, err := s.Get(id("packages", "Package", "grafana"))
	check(t, err)
	v := pkg.Spec()["values"].(spec)
	if _, exists := v["adminPasswordRef"]; exists || v["ingress"].(spec)["domain"] != "g.example.org" {
		t.Fatal(v)
	}
	if _, err := s.Get(id("credentials", "Credential", "grafana-admin")); err == nil {
		t.Fatal("generated a local password for SSO only")
	}
}
