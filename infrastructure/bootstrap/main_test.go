package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerboseProgressLeavesJSONUnchanged(t *testing.T) {
	args := []string{"--config", "../../tests/fixtures/offline/chomage.yaml", "--validate", "--json"}
	var normal, verbose, logs bytes.Buffer
	if run(t.Context(), args, &normal, &logs) != 0 || logs.Len() != 0 {
		t.Fatal("expected silent validation")
	}
	if run(t.Context(), append(args, "-v"), &verbose, &logs) != 0 || verbose.String() != normal.String() {
		t.Fatal("verbose mode changed the JSON report")
	}
	if !strings.Contains(logs.String(), "s] Reading and validating YAML resources") || !strings.Contains(logs.String(), "s] Finished") {
		t.Fatal("missing timed progress on stderr")
	}
}

func TestCLI(t *testing.T) {
	t.Setenv("TALOSCONFIG", "")
	t.Setenv("KUBECONFIG", "")
	file := "../../tests/fixtures/offline/chomage.yaml"
	state := "../../tests/fixtures/offline/observed.json"
	bad := filepath.Join(t.TempDir(), "invalid.yaml")
	if err := os.WriteFile(bad, []byte("unknown: UNPRINTABLE\n"), 0600); err != nil {
		t.Fatal(err)
	}
	testCases := []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"--config", file, "--validate"}, 0, "Valid"},
		{[]string{"--config", file, "--offline", state, "--json"}, 0, `"converged": true`},
		{[]string{"--config", file, "--offline", bad}, 1, "invalid observation JSON"},
		{[]string{"--config", bad}, 1, "rejected"},
		{[]string{"--config", file}, 1, "private instance directory"},
	}
	for _, tc := range testCases {
		var buf bytes.Buffer
		got := run(t.Context(), tc.args, &buf, &buf)
		if got != tc.code || !strings.Contains(buf.String(), tc.msg) || strings.Contains(buf.String(), "UNPRINTABLE") || strings.Contains(buf.String(), "192.0.2.") {
			t.Fatalf("code %d, %s", got, buf.String())
		}
	}
}
