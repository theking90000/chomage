package main

import (
	"strings"
	"testing"

	"github.com/theking90000/chomage/packages/git/editor"
)

func TestAnnotatePackages(t *testing.T) {
	const before = "# inventory\napiVersion: example/v1\nkind: Package\nmetadata: {name: app}\nspec: {}\n"
	const after = "---\n# unrelated\napiVersion: example/v1\nkind: Other\nmetadata: {name: app}\nspec: {}\n"
	const target = "---\napiVersion: packages.chomage.dev/v1\nkind: Package\nmetadata:\n  name: app # keep this\nspec: {chart: custom}\n"
	key := editor.ID{APIVersion: "packages.chomage.dev/v1", Kind: "Package", Name: "app"}
	pending := map[editor.ID]string{key: "true"}
	result, err := annotatePackages([]byte(before+target+after), pending)
	if err != nil {
		t.Fatal(err)
	}
	text := string(result)
	if len(pending) != 0 || !strings.HasPrefix(text, before) || !strings.HasSuffix(text, after) || !strings.Contains(text, "# keep this") || strings.Count(text, "updater.chomage.dev/policy") != 1 {
		t.Fatal(text)
	}
	if _, err := annotatePackages(result, map[editor.ID]string{key: "other"}); err == nil {
		t.Fatal("overwrote existing policy")
	}
}
