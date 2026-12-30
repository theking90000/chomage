package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscover(t *testing.T) {
	// Use real Go imports and two Git trees so that deleted inputs and
	// architecture-specific files exercise the same queries as Actions.
	root := t.TempDir()
	base := filepath.Join(t.TempDir(), "before")
	t.Setenv("GOWORK", "off")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	write := func(name, contents string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() {
		git("add", ".")
		git("-c", "user.name=CI", "-c", "user.email=ci@example.invalid", "commit", "-m", "fixture")
	}

	git("init", "-b", "main")
	write("go.mod", "module example.org/project\n\ngo 1.24\n")
	write("packages/shared/shared.go", "package shared\n")
	write("packages/client/client.go", "package client\nimport _ \"example.org/project/packages/shared\"\n")
	write("applications/editor/main.go", "package main\nimport _ \"example.org/project/packages/client\"\nfunc main() {}\n")
	write("applications/editor/Dockerfile", "FROM scratch\n")
	write("cmd/tool/main.go", "package main\nfunc main() {}\n")
	write("distribution/chomage-operator/main.go", `package main
import (
	"embed"
	_ "example.org/project/packages/shared"
)
//go:embed data/*
var data embed.FS
func main() {}
`)
	write("distribution/chomage-operator/data/keep", "keep")
	write("distribution/chomage-operator/data/delete", "remove")
	write("distribution/chomage-operator/Dockerfile", "FROM scratch\n")
	write("distribution/chomage-operator/chart/Chart.yaml", "name: operator\n")
	commit()
	git("worktree", "add", "--detach", base, "HEAD")

	editor := artifact{true, "applications/editor", "editor", false}
	operator := artifact{true, "distribution/chomage-operator", "operator", true}
	all := plan{[]string{"./applications/editor", "./cmd/tool", "./distribution/chomage-operator"}, []artifact{editor, operator}}
	check := func(baseline string, want plan) {
		t.Helper()
		if got := discover(root, baseline); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	check("", all)
	write("packages/shared/shared_test.go", "package shared\n")
	write("applications/editor/README.md", "docs")
	commit()
	check(base, plan{[]string{}, []artifact{}})
	write("distribution/chomage-operator/chart/values.yaml", "image: example")
	commit()
	check(base, plan{[]string{}, []artifact{operator}})
	git("rm", "distribution/chomage-operator/data/delete")
	commit()
	check(base, plan{[]string{"./distribution/chomage-operator"}, []artifact{operator}})
	write("packages/shared/source_arm64.go", "package shared\n")
	commit()
	check(base, plan{[]string{"./applications/editor", "./distribution/chomage-operator"}, []artifact{editor, operator}})
	write("applications/metrics-server/chart/Chart.yaml", "name: metrics-server\n")
	commit()
	standalone := artifact{false, "applications/metrics-server", "metrics-server", true}
	all.Publish = []artifact{editor, standalone, operator}
	check(base, plan{[]string{"./applications/editor", "./distribution/chomage-operator"}, all.Publish})
	chartBase := filepath.Join(t.TempDir(), "before-chart-change")
	git("worktree", "add", "--detach", chartBase, "HEAD")
	write("applications/metrics-server/chart/values.yaml", "replicas: 2")
	commit()
	check(chartBase, plan{[]string{}, []artifact{standalone}})
	write("go.sum", "")
	commit()
	check(base, all)
}
