// Command ci selects commands and Helm charts affected by a change. Run from the
// repository root with an optional second checkout of the comparison revision.
package main

import (
	"bytes"
	"encoding/json"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type artifact struct {
	Image bool   `json:"image"`
	Path  string `json:"path"`
	Name  string `json:"name"`
	Chart bool   `json:"chart"`
}

type plan struct {
	Build   []string   `json:"build"`
	Publish []artifact `json:"publish"`
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	var base string
	if len(os.Args) > 1 {
		base = os.Args[1]
	}
	result := discover(root, base)
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal(err)
	}
}

func output(dir string, env []string, name string, args ...string) []byte {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Stderr = dir, os.Stderr
	cmd.Env = append(os.Environ(), env...)
	data, err := cmd.Output()
	if err != nil {
		log.Fatal(cmd, ": ", err)
	}
	return data
}

func discover(root, base string) plan {
	changed := map[string]bool{}
	if base != "" {
		ref := strings.TrimSpace(string(output(base, nil, "git", "rev-parse", "HEAD")))
		diff := output(root, nil, "git", "diff", "--name-only", "--no-renames", "-z", ref, "HEAD")
		for _, path := range strings.Split(string(diff), "\x00") {
			changed[path] = true
			switch path {
			case "go.mod", "go.sum", "Makefile", ".dockerignore", ".github/workflows/ci.yml", ".github/ci/main.go":
				base = "" // Shared build inputs changed.
			}
		}
	}

	commands := affected(root, changed)
	if base != "" {
		// The old graph also knows about deleted source files and globbed embeds.
		old := affected(base, changed)
		for path := range commands {
			commands[path] = commands[path] || old[path]
		}
	}
	targets := maps.Clone(commands)
	result := plan{Build: []string{}, Publish: []artifact{}}
	// Standalone charts have no main package to discover through go list.
	for _, dir := range []string{"applications", "cmd", "distribution"} {
		charts, err := filepath.Glob(filepath.Join(root, dir, "*", "chart", "Chart.yaml"))
		if err != nil {
			log.Fatal(err)
		}
		for _, chart := range charts {
			path, err := filepath.Rel(root, filepath.Dir(filepath.Dir(chart)))
			if err != nil {
				log.Fatal(err)
			}
			if !executable.MatchString(path) {
				log.Fatalf("invalid chart path %s", path)
			}
			targets[path] = commands[path]
		}
	}
	owners := map[string]string{}
	for _, path := range slices.Sorted(maps.Keys(targets)) {
		build := base == "" || targets[path]
		if _, ok := commands[path]; ok && build {
			result.Build = append(result.Build, "./"+path)
		}
		image := exists(root, path+"/Dockerfile")
		chart := exists(root, path+"/chart/Chart.yaml")
		if !image && !chart {
			continue
		}
		// The chart and image share a name, e.g. operator for chomage-operator.
		name := strings.TrimPrefix(filepath.Base(path), "chomage-")
		if name == "" || strings.HasPrefix(name, "chomage-") {
			log.Fatalf("invalid release name for %s", path)
		}
		if other, ok := owners[name]; ok {
			log.Fatalf("%s and %s both publish %s", other, path, name)
		}
		owners[name] = path

		for file := range changed {
			if file == path+"/Dockerfile" || (chart && strings.HasPrefix(file, path+"/chart/")) {
				build = true
			}
		}
		if build {
			result.Publish = append(result.Publish, artifact{Image: image, Path: path, Name: name, Chart: chart})
		}
	}
	return result
}

func exists(root, path string) bool {
	_, err := os.Stat(filepath.Join(root, path))
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		log.Fatal(err)
	}
	return true
}

var executable = regexp.MustCompile(`^(applications|cmd|distribution)/[a-z0-9]+(-[a-z0-9]+)*$`)

func affected(root string, changed map[string]bool) map[string]bool {
	args := []string{"list", "-mod=readonly", "-deps",
		"-json=Dir,Name,ImportPath,Imports,GoFiles,CgoFiles,CFiles,HFiles,SFiles,SysoFiles,EmbedFiles"}
	for _, dir := range []string{"applications", "cmd", "distribution"} {
		if exists(root, dir) {
			args = append(args, "./"+dir+"/...")
		}
	}
	targets := map[string]bool{}
	// Match both the native Makefile build and the static image builds.
	for _, env := range [][]string{
		nil,
		{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"},
		{"GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0"},
	} {
		data := output(root, env, "go", args...)
		// go list -deps emits imports before their consumers.
		dirty := map[string]bool{}
		dec := json.NewDecoder(bytes.NewReader(data))
		for dec.More() {
			var pkg struct {
				Dir, Name, ImportPath string

				Imports, GoFiles, CgoFiles, CFiles, HFiles, SFiles, SysoFiles, EmbedFiles []string
			}
			if err := dec.Decode(&pkg); err != nil {
				log.Fatal(err)
			}
			dir, err := filepath.Rel(root, pkg.Dir)
			if err != nil {
				log.Fatal(err)
			}
			if strings.HasPrefix(dir, "../") {
				continue
			}
			for _, dep := range pkg.Imports {
				if dirty[dep] {
					dirty[pkg.ImportPath] = true
				}
			}
			for _, name := range slices.Concat(pkg.GoFiles, pkg.CgoFiles, pkg.CFiles, pkg.HFiles, pkg.SFiles, pkg.SysoFiles, pkg.EmbedFiles) {
				if changed[filepath.Join(dir, name)] {
					dirty[pkg.ImportPath] = true
				}
			}
			if pkg.Name == "main" {
				if !executable.MatchString(dir) {
					log.Fatalf("expected a command in applications, cmd or distribution with a lowercase hyphenated name, got %s", dir)
				}
				targets[dir] = targets[dir] || dirty[pkg.ImportPath]
			}
		}
	}
	return targets
}
