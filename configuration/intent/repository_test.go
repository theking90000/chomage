package intent

import (
	"bytes"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestRepositoryApplication(t *testing.T) {
	_, f := splitFixture(t)
	doc, err := os.ReadFile("../../applications/chomage/dashboard/examples/console.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const path = "arbitrary/client.yaml"
	for _, access := range []string{"read", "write"} {
		f[path] = bytes.Replace(doc, []byte("access: read"), []byte("access: "+access), 1)
		c, err := f.Compile()
		if err != nil {
			t.Fatal(err)
		}
		name, a, ok := c.RepositoryClient()
		if !ok || name != "console" || a.Repository.Access != access || a.Kind() != "RepositoryApplication" || c.Applications["welcome"].Kind() != "Application" {
			t.Fatal("missing or misplaced authority")
		}
		got, err := Split(c)
		if err != nil {
			t.Fatal(err)
		}
		after, err := got.Compile()
		if err != nil || !reflect.DeepEqual(after, c) {
			t.Fatal("lost access request during split", err)
		}
	}
	for _, bad := range [][2]string{
		{"access: read", "access: admin"},
		{"access: read", ""},
		{"chartDigest:", "proof:"},
		{"RepositoryApplication", "Application"},
		{"name: console", "name: welcome"},
		{"sha256:bbbb", "sha512:bbbb"},
		{"registry.example.invalid/chomage/dashboard", "registry.example.invalid/chomage/dashboard:latest"},
		{"registry.example.invalid/chomage/dashboard", "registry.example.invalid:99999/chomage/dashboard"},
		{"registry.example.invalid/chomage/dashboard", "registry.example.invalid/../dashboard"},
		{"registry.example.invalid/chomage/dashboard", "shortname/dashboard"},
		{"sha256:aaaa", "sha256:zzzz"},
		{"    resources:", "    git: {writerSecret: injected}\n    resources:"},
		{"    image:", "    binding: evil/evil\n    image:"},
		{"      repository:", "      pullSecrets: [injected]\n      repository:"},
		{"    resources:", "    arbitrary: false\n    resources:"},
	} {
		f[path] = []byte(strings.Replace(string(doc), bad[0], bad[1], 1))
		if bytes.Equal(doc, f[path]) {
			t.Fatal("invalid fixture", bad[0])
		}
		if _, err := f.Draft(); err == nil {
			t.Error("accepted invalid authority", bad)
		}
	}
	f[path] = doc
	protected := maps.Clone(f)
	protected["other.yaml"] = []byte(strings.Replace(string(doc), "name: console", "name: other", 1))
	if _, err := protected.Compile(); err == nil {
		t.Error("shared repository identity between clients")
	}
	f[RootFile] = bytes.Replace(f[RootFile], []byte("oci://"), []byte("https://"), 1)
	if _, err := f.Draft(); err == nil {
		t.Error("repository client accepted a mutable chart")
	}
}
