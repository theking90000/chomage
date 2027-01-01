package main

import (
	"fmt"
	"os"
	"testing"
)

func TestSSOIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	data := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: pocket-id-encryption}
spec: {encrypted: "example"}
`, testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(data), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	s := invoke(t, "add sso", "2", "", "main", "", "sso.example.com", "operator", "ops@example.com", "local", "auth-data", "", "y")
	check(t, doctorSSO(&wizard{Session: s}))
	pkg, err := s.Get(id("packages", "Package", "sso"))
	check(t, err)
	v := pkg.Spec()["values"].(spec)
	if v["admin"].(spec)["username"] != "operator" || v["admin"].(spec)["email"] != "ops@example.com" || v["storageClassName"] != "local" || v["pvcName"] != "auth-data" || v["credentialsRef"].(spec)["name"] != "pocket-id-encryption" || v["ingress"].(spec)["edge"] != "internet" {
		t.Fatal(v)
	}
	for _, admin := range []spec{nil, {"username": "operator"}, {"email": "ops@example.com"}, {"username": "operator", "email": "bad"}} {
		v["admin"] = admin
		if validateSSO(v) == nil {
			t.Fatalf("accepted invalid admin %v", admin)
		}
	}
	v["admin"] = spec{"username": "operator", "email": "ops@example.com"}
	delete(v, "storageClassName")
	if validateSSO(v) == nil {
		t.Fatal("accepted PVC name without storage class")
	}
}

func TestSSOGeneratedCredential(t *testing.T) {
	repo(t)
	const pass = "test-password"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	invoke(t, "add operator", "3", pass, "", testRegistry(t), "main", "n", "y")
	s := invoke(t, "add sso", "4", "", "main", "private", "sso.example.com", "operator", "ops@example.com", "local", "", "", "y", pass, "y")
	check(t, doctorSSO(&wizard{Session: s}))
	pkg, err := s.Get(id("packages", "Package", "sso"))
	check(t, err)
	if _, ok := pkg.Spec()["values"].(spec)["pvcName"]; ok {
		t.Fatal("expected chart default PVC")
	}
}
