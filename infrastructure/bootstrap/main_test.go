package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	t.Setenv("TALOSCONFIG", "")
	t.Setenv("KUBECONFIG", "")
	file := "../../examples/chomage.yaml"
	state := "../../examples/observed.json"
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
