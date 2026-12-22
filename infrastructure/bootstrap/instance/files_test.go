package instance

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

const example = "../../../tests/fixtures/offline/chomage.yaml"
const repository = "ssh://git@git.example.org/group/instance.git"

func splitFixture(t *testing.T) (Config, resources.Files) {
	t.Helper()
	c, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &coreapi.GitOps{Repository: repository, Branch: "main"}
	c.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/project"}}
	c.Applications = map[string]coreapi.Application{"welcome": {
		Package: coreapi.Package{Registry: "packages", Name: "http"}, Version: "1.2.3",
		Values: map[string]any{"machine": "beacon", "message": "First\n---\nSecond\n", "nested": map[string]any{"active": true}},
	}}
	c.Retired = map[string]string{"former": "cfed32c6-0580-427c-8e97-2f96d821fa74"}
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func fixtureDir(t *testing.T, files resources.Files) string {
	t.Helper()
	dir := t.TempDir()
	for path, b := range files {
		filename := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestExampleStream(t *testing.T) {
	want := Config{
		Cluster: Cluster{
			Name: "workshop", Talos: "v1.14.8", Kubernetes: "v1.37.1", Flux: "v2.10.2",
			Trust: Trust{
				TalosCA:      "sha256:" + strings.Repeat("a", 64),
				KubernetesCA: "sha256:" + strings.Repeat("b", 64),
				SystemUID:    "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f",
			},
		},
		Machines: map[string]coreapi.Machine{"beacon": {
			Role: "controlplane", Provisioning: &coreapi.Provisioning{Address: "192.0.2.10"}, Arch: "amd64", Firmware: "bios",
			Identity: coreapi.Identity{
				UUID: "59e927e5-2450-46c9-8682-07af5d6e0fd8", MAC: "02:00:00:00:00:10",
				Disk: "/dev/vda", Bytes: 42949672960,
			},
		}},
	}
	got, err := Load(example)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("example changed machine or trust pins", err)
	}
	f, err := resources.ReadFiles(example)
	if err != nil || len(f) != 1 {
		t.Fatal(err)
	}
	for kind, name := range map[string]string{"Cluster": "workshop", "Machine": "beacon"} {
		if path, err := Lookup(f, kind, name); err != nil || path != filepath.Base(example) {
			t.Fatal("wrong resource location", err)
		}
	}
	if path, err := Lookup(f, "Application", "absent"); err != nil || path != "" {
		t.Fatal("unexpected lookup result", err)
	}
}

func TestResourceGroups(t *testing.T) {
	const network = `apiVersion: networking.chomage.dev/v1
kind: Network
metadata: {name: private}
spec: {subnet: 10.68.0.0/24}
`
	f := resources.Files{"group.yaml": []byte(network)}
	specs, err := reader.Specs(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := specs[resources.ResourceID{Group: networkingapi.Group, Kind: "Network", Name: "private"}]; !ok {
		t.Fatal("lost the resource group")
	}
	for _, version := range []string{"chomage.dev/v1", "editor.chomage.dev/v1", "networking.chomage.dev/v2", "networking.chomage.dev"} {
		bad := resources.Files{"group.yaml": []byte(strings.Replace(network, "networking.chomage.dev/v1", version, 1))}
		if _, err := reader.Specs(bad, nil); err == nil || !strings.Contains(err.Error(), "networking.chomage.dev/v1") {
			t.Fatal("expected the owning API version in the diagnostic", version, err)
		}
	}
	if _, err := StageDeclaration(f, resources.ResourceID{Group: coreapi.Group, Kind: "Network", Name: "other"}, map[string]any{}); err == nil || len(f) != 1 {
		t.Fatal("created a resource for a group that does not own it")
	}
}

func TestStreamOrderAndGrouping(t *testing.T) {
	want, f := splitFixture(t)
	if len(f) != 5 {
		t.Fatal("expected one resource per default output file")
	}
	paths := f.Names()
	// Try every permutation. For each adjacent pair, independently choose
	// a document marker or a new file under an unrelated directory.
	var permute func(int)
	permute = func(i int) {
		if i < len(paths) {
			for j := i; j < len(paths); j++ {
				paths[i], paths[j] = paths[j], paths[i]
				permute(i + 1)
				paths[i], paths[j] = paths[j], paths[i]
			}
			return
		}
		for mask := 0; mask < 1<<(len(paths)-1); mask++ {
			streams := resources.Files{}
			name := "deeply/nested/home.yaml"
			for j, path := range paths {
				if j > 0 && mask&(1<<(j-1)) != 0 {
					name = fmt.Sprintf("elsewhere/%d.yaml", j)
				}
				if len(streams[name]) > 0 {
					streams[name] = append(streams[name], []byte("---\n")...)
				}
				streams[name] = append(streams[name], f[path]...)
			}
			c, err := Compile(streams)
			if err != nil || !reflect.DeepEqual(c, want) {
				t.Fatalf("order %v grouping %d changed intent, %v", paths, mask, err)
			}
		}
	}
	permute(0)
	relocated := resources.Files{}
	for i, path := range paths {
		relocated[fmt.Sprintf("a/%d/b/whatever.yaml", i)] = f[path]
	}
	dir := fixtureDir(t, relocated)
	got, err := Load(dir)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("recursive load changed intent", err)
	}
	if c, err := Load(filepath.Join(dir, relocated.Names()[0])); err == nil || !reflect.DeepEqual(c, Config{}) {
		t.Fatal("single file unexpectedly read its siblings")
	}
}

func resource(t *testing.T, f resources.Files, kind, name string) []byte {
	t.Helper()
	path, err := Lookup(f, kind, name)
	if err != nil || path == "" {
		t.Fatalf("missing %s %s, %v", kind, name, err)
	}
	return f[path]
}

func TestPutPreservesNeighbors(t *testing.T) {
	c, f := splitFixture(t)
	records := [][]byte{
		resource(t, f, "Application", "welcome"),
		resource(t, f, "Cluster", "workshop"),
		resource(t, f, "Machine", "beacon"),
		resource(t, f, "Registry", "packages"),
	}
	const path = "team/one-stream.yaml"
	const fallback = "not-the-input.yaml"
	machine := c.Machines["beacon"]
	machine.Hostname = "beacon-node"
	for i, tc := range []struct {
		kind, name string
		spec       any
	}{
		{"Application", "welcome", coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "http"}, Version: "2.0.0"}},
		{"Cluster", "workshop", offlineCluster{coreapi.ClusterSpec{Repository: repository, Talos: "v1.14.9", Kubernetes: c.Cluster.Kubernetes, Flux: c.Cluster.Flux}, c.Cluster.Trust}},
		{"Machine", "beacon", machine},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			separator := []byte("---\n")
			old := bytes.Join(records, separator)
			stream := resources.Files{path: bytes.Clone(old)}
			if err := Put(stream, tc.kind, tc.name, fallback, tc.spec); err != nil {
				t.Fatal(err)
			}
			got := stream[path]
			if len(stream) != 1 || bytes.Equal(old, got) {
				t.Fatal("updated the wrong file")
			}
			fresh, err := resources.Encode(distribution.NewResource(tc.kind, tc.name, tc.spec))
			if err != nil {
				t.Fatal(err)
			}
			expected := slices.Clone(records)
			expected[i] = fresh
			if !bytes.Equal(got, bytes.Join(expected, separator)) {
				t.Fatal("rewrote adjacent documents")
			}
			if _, err := Compile(stream); err != nil {
				t.Fatal("edit broke the stream", err)
			}
			if err := Put(stream, tc.kind, tc.name, fallback, tc.spec); err != nil || !bytes.Equal(got, stream[path]) {
				t.Fatal("second edit was not idempotent", err)
			}
		})
	}
	stream := resources.Files{path: bytes.Join(records, []byte("---\n"))}
	old := bytes.Clone(stream[path])
	for _, dest := range []string{path, "../escape.yaml"} {
		if err := Put(stream, "Application", "other", dest, c.Applications["welcome"]); err == nil || !bytes.Equal(old, stream[path]) || len(stream) != 1 {
			t.Fatal("addition overwrote an unrelated resource or escaped the instance")
		}
	}
	if err := Put(stream, "Application", "other", fallback, c.Applications["welcome"]); err != nil {
		t.Fatal(err)
	}
	if path, err := Lookup(stream, "Application", "other"); err != nil || path != fallback {
		t.Fatal("wrong creation path", err)
	}
}

func reject(t *testing.T, f resources.Files) {
	t.Helper()
	for _, compile := range []func(resources.Files) (Config, error){Compile, Draft} {
		got, err := compile(f)
		if err == nil || !reflect.DeepEqual(got, Config{}) || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatal("bad input authorized a configuration, exposed partial state, or leaked a raw value")
		}
	}
}

func TestStrictResourceStreams(t *testing.T) {
	_, f := splitFixture(t)
	stream := string(bytes.Join([][]byte{
		resource(t, f, "Cluster", "workshop"), resource(t, f, "Machine", "beacon"),
		resource(t, f, "Application", "welcome"), resource(t, f, "RetiredMachine", "former"),
		resource(t, f, "Registry", "packages"),
	}, []byte("---\n")))
	if _, err := Compile(resources.Files{"valid.yaml": []byte(stream)}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"missing-version", "apiVersion: chomage.dev/v1\n", ""},
		{"wrong-version", "chomage.dev/v1", "UNPRINTABLE"},
		{"old-version", "chomage.dev/v1", "chomage/v1"},
		{"layout-in-envelope", "kind: Cluster", "kind: Cluster\nlayout: files"},
		{"layout-in-spec", "talos:", "layout: files\n  talos:"},
		{"schema-in-spec", "talos:", "schema: chomage/v1\n  talos:"},
		{"unknown-kind", "kind: Machine", "kind: UNPRINTABLE"},
		{"unknown-envelope", "kind: Cluster", "kind: Cluster\nunexpected: UNPRINTABLE"},
		{"duplicate-kind", "kind: Cluster", "kind: Cluster\nkind: Cluster"},
		{"unknown-metadata", "name: workshop", "name: workshop\n  owner: UNPRINTABLE"},
		{"duplicate-name", "name: workshop", "name: workshop\n  name: workshop"},
		{"bad-name", "name: workshop", "name: UNPRINTABLE"},
		{"boolean-cluster-name", "name: workshop", "name: true"},
		{"boolean-application-name", "name: welcome", "name: false"},
		{"ambiguous-machine-name", "name: beacon", "name: on"},
		{"boolean-retired-name", "name: former", "name: false"},
		{"boolean-hostname", "role: controlplane", "role: controlplane\n  hostname: true"},
		{"sync-namespace", "talos:", "syncNamespace: my-sync\n  talos:"},
		{"workload-namespace", "talos:", "workloadNamespace: my-apps\n  talos:"},
		{"empty-application-digest", "version: 1.2.3", "version: 1.2.3\n  digest: \"\""},
		{"scalar-package", "package:\n    registry: packages\n    name: http", "package: http"},
		{"missing-registry", "    registry: packages\n", ""},
		{"unknown-registry", "registry: packages", "registry: unknown"},
		{"boolean-registry", "registry: packages", "registry: false"},
		{"boolean-package", "name: http", "name: true"},
		{"ambiguous-package", "name: http", "name: no"},
		{"float-disk-size", "42949672960", "42949672960.0"},
		{"scalar-spec", "spec:\n  repository:", "spec: UNPRINTABLE\n  repository:"},
		{"unknown-cluster", "talos:", "mistake: UNPRINTABLE\n  talos:"},
		{"duplicate-cluster", "talos:", "talos: v1.2.3\n  talos:"},
		{"unknown-trust", "talosCA:", "secret: UNPRINTABLE\n    talosCA:"},
		{"wrong-trust", "systemUID:", "systemUID: UNPRINTABLE #"},
		{"unknown-identity", "uuid:", "typo: UNPRINTABLE\n    uuid:"},
		{"duplicate-disk", "disk: /dev/vda", "disk: /dev/vda\n    disk: /dev/vda"},
		{"invalid-bytes", "42949672960", "UNPRINTABLE"},
		{"unknown-machine", "role:", "sshPrivateKey: UNPRINTABLE\n  role:"},
		{"misspelled-address", "address:", "adress:"},
		{"duplicate-arch", "arch:", "arch: arm64\n  arch:"},
		{"duplicate-spec", "role:", "role: controlplane\nspec:\n  role:"},
		{"not-address", "192.0.2.10", "target.example.org"},
		{"multicast-mac", "02:00:", "ff:00:"},
		{"arm-bios", "amd64", "arm64"},
		{"no-control-plane", "controlplane", "worker"},
		{"zero-size", "42949672960", "0"},
		{"partition", "/dev/vda", "/dev/nvme0n1p2"},
		{"unknown-application", "package:", "unknown: UNPRINTABLE\n  package:"},
		{"duplicate-values", "active: true", "active: true\n      active: false"},
		{"unknown-retirement", "uuid: cfed", "secret: UNPRINTABLE\n  uuid: cfed"},
		{"invalid-package", "name: http", "name: UNPRINTABLE"},
		{"unversioned", "version: 1.2.3", "version: latest"},
		{"unknown-machine-reference", "machine: beacon", "machine: UNPRINTABLE"},
		{"non-string-machine-reference", "machine: beacon", "machine: [beacon]"},
		{"credentialed-git", repository, "ssh://git:UNPRINTABLE@git.example.org/repo"},
		{"cluster-registry", repository, repository + "\n  registry: packages"},
		{"cluster-charts", repository, repository + "\n  charts: oci://charts.example.org/project"},
		{"unexpected-branch", "repository:", "branch: other\n  repository:"},
		{"merge", "spec:", "spec:\n  <<: {unknown: UNPRINTABLE}"},
		{"anchor", "spec:", "spec: &private"},
		{"tag", "role: controlplane", "role: !!str controlplane"},
		{"null", "active: true", "active: null"},
		{"non-string-key", "active: true", "123: UNPRINTABLE"},
		{"over-nested", "active: true", "active: " + strings.Repeat("[", 40) + "UNPRINTABLE" + strings.Repeat("]", 40)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(stream, tc.from, tc.to, 1)
			if raw == stream {
				t.Fatal("fixture no longer exercises this case")
			}
			reject(t, resources.Files{"input.yaml": []byte(raw)})
		})
	}
	for name, doc := range map[string]string{
		"empty": "", "comment": "# no resource\n", "empty-trailer": stream + "---\n",
		"broken-trailer": stream + "---\n[UNPRINTABLE", "scalar-trailer": stream + "---\nUNPRINTABLE\n",
		"sequence": "- UNPRINTABLE\n", "no-cluster": string(resource(t, f, "Machine", "beacon")),
		"no-machines":       string(resource(t, f, "Cluster", "workshop")),
		"repeated-stream":   stream + "---\n" + stream,
		"multiple-clusters": stream + "---\n" + strings.Replace(string(resource(t, f, "Cluster", "workshop")), "workshop", "second", 1),
	} {
		t.Run(name, func(t *testing.T) { reject(t, resources.Files{"group.yaml": []byte(doc)}) })
	}
	for _, sameFile := range []bool{false, true} {
		g := maps.Clone(f)
		path, _ := Lookup(g, "Machine", "beacon")
		if sameFile {
			g[path] = bytes.Join([][]byte{g[path], g[path]}, []byte("---\n"))
		} else {
			g["secondary/renamed.yaml"] = g[path]
		}
		reject(t, g)
		if path, err := Lookup(g, "Cluster", "workshop"); err == nil || path != "" {
			t.Fatal("lookup skipped a duplicate later in the input")
		}
	}
}

func TestOperatorSelfUpdateYAML(t *testing.T) {
	_, files := splitFixture(t)
	path, err := Lookup(files, "Cluster", "workshop")
	if err != nil {
		t.Fatal(err)
	}
	cluster := string(files[path])
	for _, field := range []string{"selfUpgrade: true", "UNPRINTABLE: false", "upgrade: UNPRINTABLE"} {
		files[path] = []byte(strings.Replace(cluster, "spec:\n", "spec:\n  operator:\n    "+field+"\n", 1))
		_, err := Compile(files)
		if err == nil || !strings.Contains(err.Error(), "unknown field in spec.operator, expected spec.operator.selfUpdate") || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatalf("expected a safe operator field diagnostic, got %v", err)
		}
	}
	for _, value := range []string{"true", "false", `"true"`, "yes", "1"} {
		files[path] = []byte(strings.Replace(cluster, "spec:\n", "spec:\n  operator:\n    selfUpdate: "+value+"\n", 1))
		c, err := Compile(files)
		if value == "true" || value == "false" {
			if err != nil || c.Cluster.Operator.SelfUpdate != (value == "true") {
				t.Fatalf("selfUpdate %s decoded incorrectly, %v", value, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "spec.operator.selfUpdate requires unquoted true or false") {
			t.Fatalf("expected a boolean error for %s, got %v", value, err)
		}
	}
}

func TestChartScalars(t *testing.T) {
	_, base := splitFixture(t)
	const app = `apiVersion: chomage.dev/v1
kind: Application
metadata: {name: "true"}
spec:
  package: {registry: packages, name: "off"}
  version: 1.2.3
  values:
    options: [{enabled: true, disabled: false}, 0.1, 1.25e-2, 0, "on", "no"]
    "yes": "2026-01-02"
    limit: 9007199254740991
    identifier: "9007199254740993"
`
	const p = "any folder/another.yaml"
	base[p] = []byte(app)
	c, err := Compile(base)
	if err != nil {
		t.Fatal(err)
	}
	a := c.Applications["true"]
	if a.Package.Name != "off" || a.Values["yes"] != "2026-01-02" || a.Values["identifier"] != "9007199254740993" ||
		!reflect.DeepEqual(a.Values["options"], []any{map[string]any{"enabled": true, "disabled": false}, 0.1, 0.0125, 0, "on", "no"}) {
		t.Fatal("quoted strings or chart scalar types changed")
	}
	for _, value := range []string{
		"yes", "NO", "On", "off", "Y", "n", "1:23", "2026-01-02",
		"0x10", "012", "08", "1_000", ".NaN", ".inf", "-.Inf", "1e-999999",
		"9007199254740993", "-9007199254740993", "9.007199254740993e15", "0.10000000000000001",
	} {
		t.Run(value, func(t *testing.T) {
			f := maps.Clone(base)
			f[p] = []byte(strings.Replace(app, "enabled: true", "enabled: "+value, 1))
			reject(t, f)
		})
	}
	base[p] = []byte(strings.Replace(app, `"yes":`, "yes:", 1))
	reject(t, base)
}

func TestFilesystemBoundaries(t *testing.T) {
	b, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	entry := "inside/original.yaml"
	dir := fixtureDir(t, resources.Files{entry: b, "README.md": []byte("notes"), ".hidden/other.yaml": []byte("not an input")})
	f, err := resources.ReadFiles(dir)
	if err != nil || !reflect.DeepEqual(f, resources.Files{entry: b}) {
		t.Fatal("unexpected inputs", err)
	}
	if err := os.Symlink(filepath.Join(dir, entry), filepath.Join(dir, "alias.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{dir, filepath.Join(dir, "alias.yaml")} {
		if files, err := resources.ReadFiles(name); err == nil || files != nil {
			t.Fatal("accepted a symlink or partial input")
		}
	}
	if _, err := Load(filepath.Join(dir, entry)); err != nil {
		t.Fatal("explicit file included sibling resources", err)
	}
	for _, name := range []string{"a.yml", "ops/kustomization.yaml", "ops/Kustomization", "ops/kustomization.yml", ".sourceignore", "empty.yaml", "hidden/.key.yaml"} {
		t.Run(name, func(t *testing.T) {
			other := b
			if name == "empty.yaml" {
				other = nil
			}
			dir := fixtureDir(t, resources.Files{entry: b, name: other})
			if files, err := resources.ReadFiles(dir); err == nil || files != nil {
				t.Fatal("partial discovery despite disallowed entry")
			}
		})
	}
	for _, name := range []string{"", "/a.yaml", "sub/../x.yaml", "sub//x.yaml", "./x.yaml", "x.yml", "C:/x.yaml", "a\\b.yaml",
		"x\ny.yaml", " leading.yaml", "trailing /file.yaml", "a/.hidden/b.yaml", "sub/KUSTOMIZATION.yaml",
		strings.Repeat("x", 251) + ".yaml", strings.Repeat("foo/", 256) + "a.yaml"} {
		if resources.ResourcePath(name) {
			t.Fatal("invalid resource path accepted")
		}
		reject(t, resources.Files{name: b})
	}
	if files, err := resources.ReadFiles(t.TempDir()); err == nil || files != nil {
		t.Fatal("accepted empty instance")
	}
}

func TestResourceLimits(t *testing.T) {
	dir := t.TempDir()
	for i, size := range []int64{resources.MaxResourceFile, resources.MaxResourceFile, 1} {
		path := filepath.Join(dir, fmt.Sprintf("file%d.yaml", i))
		if err := os.WriteFile(path, []byte("#"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
	}
	if f, err := resources.ReadFiles(dir); err == nil || f != nil {
		t.Fatal("combined limit not enforced")
	}
	path := filepath.Join(dir, "file0.yaml")
	if err := os.Truncate(path, resources.MaxResourceFile+1); err != nil {
		t.Fatal(err)
	}
	if f, err := resources.ReadFiles(path); err == nil || f != nil {
		t.Fatal("file limit not enforced")
	}
	files := resources.Files{}
	var stream bytes.Buffer
	for i := range resources.MaxFiles + 1 {
		name := fmt.Sprintf("resource-%d", i)
		raw, err := resources.Encode(distribution.NewResource("Application", name, coreapi.Application{Package: coreapi.Package{Registry: "packages", Name: "http"}, Version: "1.2.3"}))
		if err != nil {
			t.Fatal(err)
		}
		files[name+".yaml"] = raw
		stream.WriteString("---\n")
		stream.Write(raw)
	}
	for _, f := range []resources.Files{files, {"combined.yaml": stream.Bytes()}} {
		if _, err := Lookup(f, "Application", "resource-0"); err == nil {
			t.Fatal("accepted oversized resource set")
		}
	}
	_, f := splitFixture(t)
	appPath, _ := Lookup(f, "Application", "welcome")
	f[appPath] = bytes.Replace(f[appPath], []byte("First"), bytes.Repeat([]byte("X"), resources.MaxDocument+1), 1)
	reject(t, f)
}

func FuzzResources(f *testing.F) {
	b, err := os.ReadFile(example)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b)
	f.Add([]byte("---\n"))
	f.Add(bytes.Join([][]byte{b, b}, []byte("---\n")))
	f.Add([]byte("apiVersion: chomage.dev/v1\nkind: Cluster\nmetadata: {name: demo}\nspec: {}\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		files := resources.Files{"group.yaml": data}
		c, err := Compile(files)
		if err != nil {
			if !reflect.DeepEqual(c, Config{}) {
				t.Fatal("partial configuration escaped after validation error")
			}
			return
		}
		if err := c.Validate(); err != nil {
			t.Fatal("inconsistent validation", err)
		}
		if path, err := Lookup(files, "Cluster", c.Cluster.Name); err != nil || path != "group.yaml" {
			t.Fatal("compiled cluster disappeared", err)
		}
	})
}
