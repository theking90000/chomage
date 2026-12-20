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

func TestLiveCommandsRequirePinBeforeSession(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile("../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte("  talos:"), []byte("  repository: ssh://git@git.example.org/group/instance.git\n  talos:"), 1)
	if err := os.WriteFile(filepath.Join(dir, "instance.yaml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"--config", dir}
	if run(t.Context(), append(args, "--validate"), &out, &out) != 0 {
		t.Fatal(out.String())
	}
	for _, live := range [][]string{append(args, "--plan"), args} {
		out.Reset()
		if run(t.Context(), live, &out, &out) != 2 || !strings.Contains(out.String(), "requires Application/chomage") {
			t.Fatalf("%v should stop at the missing pin, got %s", live, out.String())
		}
	}
}

func TestKubernetesAccessCLI(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"create", "--help"}, {"export", "--help"}, {"export", "kubeconfig", "--help"}} {
		var out bytes.Buffer
		if run(t.Context(), args, &out, &out) != 0 || !strings.Contains(strings.ToLower(out.String()), "kubernetesaccess") && !strings.Contains(out.String(), "kubeconfig <name>") {
			t.Fatalf("missing help for %v", args)
		}
	}
	for _, args := range [][]string{{"export", "kubeconfig"}, {"export", "kubeconfig", "../admin"}, {"export", "kubeconfig", "alice", "extra"}} {
		var out, logs bytes.Buffer
		if run(t.Context(), args, &out, &logs) == 0 || out.Len() != 0 || !strings.Contains(logs.String(), "kubeconfig <name>") {
			t.Fatalf("unexpected export for %v", args)
		}
	}
}
