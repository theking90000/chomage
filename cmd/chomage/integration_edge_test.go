package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestEdgeIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	registry := fmt.Sprintf("apiVersion: packages.chomage.dev/v1\nkind: Repository\nmetadata: {name: official}\nspec: {url: %q}\n", testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(registry), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	invoke(t, "add edge", "1", "", "main", "n")
	invoke(t, "add edge", "2", "", "main", "y")
	invoke(t, "add edge", "2", "public", "paris", "", "", "", "n", "n")
	s := invoke(t, "add edge", "3", "public", "paris", "", "", "", "y", "berlin", "subnet", "192.168.0.0/24", "n", "y")
	check(t, doctorEdge(&wizard{Session: s}))
	_, err = s.Get(id("edge", "Edge", "public"))
	check(t, err)
	for input, want := range map[string]string{
		"public\nparis\naddress\n10.0.0.1\nn\n":    "already exists",
		"office\nparis\naddress\ninvalid\n":        "select one",
		"office\nparis\n\n\n\ny\nparis\n\n\n\nn\n": "duplicate machine",
	} {
		var out bytes.Buffer
		if err := run("add edge", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err, out.String())
		}
	}
	_, err = cleanHead()
	check(t, err)
}
