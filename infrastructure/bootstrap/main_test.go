package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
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
		{[]string{"--config", file, "--validate"}, 0, "supported platform versions"},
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

func TestUnsupportedPlatformVersions(t *testing.T) {
	base, err := os.ReadFile("../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ component, supported, requested string }{
		{"Talos", versions.Talos, "v1.13.4"},
		{"Kubernetes", versions.Kubernetes, "v1.37.2"},
		{"Flux", versions.Flux, "v2.10.1"},
	} {
		t.Run(tc.component, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cluster.yaml")
			data := bytes.Replace(base, []byte(tc.supported), []byte(tc.requested), 1)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--config", path, "--validate"}
			var out, logs bytes.Buffer
			if run(t.Context(), args, &out, &logs) != 3 || logs.Len() != 0 {
				t.Fatal("expected an offline installation blocker", out.String(), logs.String())
			}
			for _, want := range []string{"Valid configuration", tc.component + " " + tc.requested, versions.Talos, versions.Kubernetes, versions.Flux} {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("missing %q in %s", want, out.String())
				}
			}
			var report map[string]any
			var raw bytes.Buffer
			if run(t.Context(), append(args, "--json"), &raw, &logs) != 3 || json.Unmarshal(raw.Bytes(), &report) != nil ||
				report["valid"] != true || report["ready"] != false {
				t.Fatal("expected valid declarations with unsupported versions", raw.String())
			}
			if reason, _ := report["versionMismatch"].(string); reason == "" || !strings.Contains(out.String(), reason) {
				t.Fatal("JSON and text disagree", raw.String())
			}
			out.Reset()
			if run(t.Context(), []string{"--config", path, "--offline", "../../tests/fixtures/offline/observed.json", "--json"}, &out, &logs) != 2 ||
				!strings.Contains(out.String(), strings.ToLower(tc.component)+"-version") {
				t.Fatal("unexpectedly blocked inspection", out.String(), logs.String())
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(data, after) {
				t.Fatal("changed the declared versions")
			}
		})
	}
}

func TestLiveCommandsCheckPrerequisitesBeforeSession(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile("../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte("  talos:"), []byte("  repository: ssh://git@git.example.org/group/instance.git\n  talos:"), 1)
	for _, tc := range []struct {
		yaml     []byte
		validate int
		want     string
	}{
		{data, 0, "requires Application/chomage"},
		{bytes.Replace(data, []byte(versions.Kubernetes), []byte("v1.37.2"), 1), 3, "Kubernetes v1.37.2"},
	} {
		if err := os.WriteFile(filepath.Join(dir, "instance.yaml"), tc.yaml, 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		args := []string{"--config", dir}
		if run(t.Context(), append(args, "--validate"), &out, &out) != tc.validate {
			t.Fatal(out.String())
		}
		for _, live := range [][]string{append(args, "--plan"), args} {
			out.Reset()
			if run(t.Context(), live, &out, &out) != 2 || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("%v should report %q, got %s", live, tc.want, out.String())
			}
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

func TestValidateExternalSchemas(t *testing.T) {
	cluster, err := os.ReadFile("../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../../applications/http/examples/hello.yaml")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "checkout.yaml")
	const schemas = "../../applications/http/chart/crds"
	unknownField := strings.Replace(string(example), "message: Hello!", "message: Hello!\n  typo: true", 1)
	for _, tc := range []struct {
		spec     string
		options  []string
		code     int
		contains string
	}{
		{string(example), nil, 0, "Deferred schema validation for http.example.org/v1alpha1 HTTPMessage"},
		{string(example), []string{"--json"}, 0, `"deferredSchemas":["http.example.org/v1alpha1 HTTPMessage"]`},
		{string(example), []string{"--json", "--schemas", schemas}, 0, `{"valid":true}`},
		{unknownField, []string{"--json"}, 0, `"deferredSchemas":["http.example.org/v1alpha1 HTTPMessage"]`},
		{unknownField, []string{"--schemas", schemas + "/httpmessages.yaml"}, 1, "HTTPMessage/hello"},
		{strings.Replace(string(example), "Hello!", "false", 1), []string{"--schemas", schemas}, 1, "HTTPMessage/hello"},
		{strings.Replace(string(example), "v1alpha1", "v2", 1), []string{"--schemas", schemas}, 1, "missing schema for http.example.org/v2 HTTPMessage"},
	} {
		if err := os.WriteFile(path, []byte(tc.spec+"\n---\n"+string(cluster)), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if code := run(t.Context(), append([]string{"--validate", "--config", path}, tc.options...), &out, &out); code != tc.code || !strings.Contains(out.String(), tc.contains) {
			t.Fatalf("options %v: got exit %d %q", tc.options, code, out.String())
		}
	}
	var out bytes.Buffer
	if run(t.Context(), []string{"--schemas", schemas}, &out, &out) == 0 || !strings.Contains(out.String(), "requires --validate") {
		t.Fatal("--schemas accepted outside offline validation")
	}
}
