package main

import (
	"fmt"
	"os"
	"testing"
)

func TestIngressInstallsWithoutEdges(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf("apiVersion: packages.chomage.dev/v1\nkind: Repository\nmetadata: {name: official}\nspec: {url: %q}\n", testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	s := invoke(t, "add ingress", "2", "", "main", "y")
	check(t, doctorIngress(&wizard{Session: s}))
	_, err = s.Get(id("packages", "Package", "ingress"))
	check(t, err)
}
