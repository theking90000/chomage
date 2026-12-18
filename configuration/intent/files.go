package intent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
)

const RootFile = "chomage.yaml"
const ServiceIndex = "resources/services/kustomization.yaml"
const LocalAPIVersion = "chomage.dev/v1"
const maxBundle = 4 * MaxDocument
const maxFiles = 512

// Files is a complete, bounded snapshot used by bootstrap and by the editor.
// It never includes secrets, recovery archives or unrelated repository files.
type Files map[string][]byte

func (f Files) Names() []string { return slices.Sorted(maps.Keys(f)) }

func ResourcePath(p string) bool {
	if p == ServiceIndex {
		return false
	}
	prefix, file := filepath.Split(p)
	return (prefix == "resources/machines/" || prefix == "resources/services/") && strings.HasSuffix(file, ".yaml") && Name(strings.TrimSuffix(file, ".yaml"))
}

func readFile(root *os.Root, p string) ([]byte, error) {
	info, err := root.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxDocument {
		return nil, errors.New("expected a regular configuration file of at most 1 MiB")
	}
	f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("cannot open configuration file")
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() {
		return nil, errors.New("configuration file changed during discovery")
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxDocument+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, errors.New("incomplete or changing configuration file")
	}
	return b, nil
}

func ReadFiles(path string) (Files, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, errors.New("cannot open instance directory")
	}
	defer root.Close()
	b, err := readFile(root, filepath.Base(path))
	if err != nil {
		return nil, fmt.Errorf("instance root, %w", err)
	}
	var c Config
	if err = strict(bytes.NewReader(b), &c); err != nil {
		return nil, fmt.Errorf("%s, %w", RootFile, err)
	}
	f := Files{RootFile: b}
	if c.Layout == "" {
		if filepath.Base(path) == RootFile {
			if _, err = root.Lstat("resources"); !errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("resources directory requires layout: files")
			}
		}
		return f, nil
	}
	if c.Layout != "files" {
		return nil, errors.New("unknown layout, expected files")
	}
	total := len(b)
	directories := map[string]bool{"resources": false, "resources/machines": false, "resources/services": false}
	err = fs.WalkDir(root.FS(), "resources", func(name string, e fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return errors.New("incomplete resources directory, check out the full instance")
		}
		if e.IsDir() {
			if _, known := directories[name]; !known {
				return errors.New("unexpected directory under resources")
			}
			directories[name] = true
			return nil
		}
		if !e.Type().IsRegular() {
			return errors.New("resource symlinks and special files are forbidden")
		}
		if name == ServiceIndex {
			if _, err := readFile(root, name); err != nil {
				return err
			}
			return nil
		}
		if name == "resources/machines/.gitkeep" || name == "resources/services/.gitkeep" {
			stat, err := e.Info()
			if err != nil || stat.Size() != 0 {
				return errors.New("expected empty .gitkeep")
			}
			return nil
		}
		if !ResourcePath(name) {
			return errors.New("only <dns-label>.yaml files are allowed in resources/machines and resources/services")
		}
		if len(f) >= maxFiles {
			return errors.New("too many resource files")
		}
		data, err := readFile(root, name)
		if err != nil {
			return fmt.Errorf("%s, %w", name, err)
		}
		total += len(data)
		if total > maxBundle {
			return errors.New("combined instance exceeds 4 MiB")
		}
		f[name] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !directories["resources/machines"] || !directories["resources/services"] {
		return nil, errors.New("expected both resources/machines and resources/services directories, retain .gitkeep when empty")
	}
	return f, nil
}

type metadata struct {
	Name string `yaml:"name"`
}
type serviceDocument struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   metadata `yaml:"metadata"`
	Spec       Service  `yaml:"spec"`
}
type resource struct {
	APIVersion string    `yaml:"apiVersion,omitempty"`
	Metadata   *metadata `yaml:"metadata,omitempty"`
	Kind       string    `yaml:"kind"`
	Name       string    `yaml:"name"`
	Spec       yaml.Node `yaml:"spec,omitempty"`
}

func (c *Config) addResource(path string, b []byte) error {
	var r resource
	if err := strict(bytes.NewReader(b), &r); err != nil {
		return err
	}
	if r.APIVersion != "" || r.Metadata != nil {
		if r.APIVersion != LocalAPIVersion || r.Kind != "Service" || r.Metadata == nil || r.Name != "" {
			return errors.New("expected a local Service with apiVersion chomage.dev/v1 and metadata.name")
		}
		r.Name = r.Metadata.Name
	}
	if !Name(r.Name) || r.Name+".yaml" != filepath.Base(path) {
		return errors.New("resource name must equal the filename without .yaml")
	}
	machine := strings.HasPrefix(path, "resources/machines/")
	decode := func(out any) error {
		if r.Spec.Kind != yaml.MappingNode {
			return errors.New("spec mapping required")
		}
		// Decode the original document a second time with the exact field set for
		// its kind. Line numbers remain relative to the editor's resource file.
		switch v := out.(type) {
		case *Machine:
			var typed typedResource[Machine]
			if err := strict(bytes.NewReader(b), &typed); err != nil {
				return err
			}
			*v = typed.Spec
		case *Service:
			if r.Metadata != nil {
				var doc serviceDocument
				if err := strict(bytes.NewReader(b), &doc); err != nil {
					return err
				}
				*v = doc.Spec
				return nil
			}
			var typed typedResource[Service]
			if err := strict(bytes.NewReader(b), &typed); err != nil {
				return err
			}
			*v = typed.Spec
		default:
			return errors.New("invalid resource type")
		}
		return nil
	}
	switch {
	case machine && r.Kind == "Machine":
		var m Machine
		if err := decode(&m); err != nil {
			return err
		}
		c.Machines[r.Name] = m
	case machine && r.Kind == "RetiredMachine":
		var typed typedResource[retirement]
		if err := strict(bytes.NewReader(b), &typed); err != nil {
			return err
		}
		if c.Retired == nil {
			c.Retired = map[string]string{}
		}
		c.Retired[r.Name] = typed.Spec.UUID
	case !machine && r.Kind == "Service":
		var s Service
		if err := decode(&s); err != nil {
			return err
		}
		c.Services[r.Name] = s
	case !machine && r.Kind == "RetiredService":
		if r.Spec.Kind != 0 {
			return errors.New("RetiredService has no spec")
		}
		c.RetireServices = append(c.RetireServices, r.Name)
	default:
		return errors.New("resource kind must match its directory")
	}
	return nil
}

type typedResource[T any] struct {
	Kind string `yaml:"kind"`
	Name string `yaml:"name"`
	Spec T      `yaml:"spec"`
}
type retirement struct {
	UUID string `yaml:"uuid"`
}

func (f Files) Compile() (Config, error) { return f.compile(false) }

// Draft allows editing an initially empty template with no trust anchors. It
// cannot be used to authorize delivery, observation or machine operations.
func (f Files) Draft() (Config, error) { return f.compile(true) }
func (f Files) compile(draft bool) (Config, error) {
	var c Config
	if len(f) == 0 || len(f) > maxFiles {
		return Config{}, errors.New("invalid instance file count")
	}
	if err := strict(bytes.NewReader(f[RootFile]), &c); err != nil {
		return Config{}, fmt.Errorf("%s, %w", RootFile, err)
	}
	if c.Layout == "files" {
		if c.Machines != nil || c.Services != nil || c.Retired != nil || c.RetireServices != nil {
			return Config{}, errors.New("layout files forbids inline inventories and retirement lists")
		}
		c.Machines = map[string]Machine{}
		if c.GitOps != nil {
			c.Services = map[string]Service{}
		}
		total := len(f[RootFile])
		for _, p := range f.Names() {
			if p == RootFile {
				continue
			}
			if !ResourcePath(p) {
				return Config{}, errors.New("invalid resource path")
			}
			total += len(f[p])
			if total > maxBundle {
				return Config{}, errors.New("combined instance exceeds 4 MiB")
			}
			if strings.HasPrefix(p, "resources/services/") && c.GitOps == nil {
				return Config{}, errors.New("services require gitops configuration")
			}
			if err := c.addResource(p, f[p]); err != nil {
				return Config{}, fmt.Errorf("%s, %w", p, err)
			}
		}
	} else if len(f) != 1 {
		return Config{}, errors.New("resource files require layout: files")
	}
	if err := c.validate(draft); err != nil {
		return Config{}, err
	}
	return c, nil
}
func Load(path string) (Config, error) {
	files, err := ReadFiles(path)
	if err != nil {
		return Config{}, err
	}
	return files.Compile()
}

// Split returns an instance in the canonical file layout without changing the
// caller's model or writing files.
func Split(c Config) (Files, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	out := Files{}
	emit := func(path string, obj any) error {
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(obj); err != nil {
			return errors.New("cannot encode configuration")
		}
		if err := enc.Close(); err != nil {
			return err
		}
		out[path] = buf.Bytes()
		return nil
	}
	for n, m := range c.Machines {
		if err := emit("resources/machines/"+n+".yaml", typedResource[Machine]{"Machine", n, m}); err != nil {
			return nil, err
		}
	}
	for n, id := range c.Retired {
		if err := emit("resources/machines/"+n+".yaml", typedResource[retirement]{"RetiredMachine", n, retirement{id}}); err != nil {
			return nil, err
		}
	}
	for n, s := range c.Services {
		if err := emit("resources/services/"+n+".yaml", serviceDocument{LocalAPIVersion, "Service", metadata{n}, s}); err != nil {
			return nil, err
		}
	}
	for _, n := range c.RetireServices {
		if err := emit("resources/services/"+n+".yaml", resource{Kind: "RetiredService", Name: n}); err != nil {
			return nil, err
		}
	}
	c.Machines = nil
	c.Retired = nil
	c.Services = nil
	c.RetireServices = nil
	c.Layout = "files"
	if err := emit(RootFile, c); err != nil {
		return nil, err
	}
	if _, err := out.Compile(); err != nil {
		return nil, err
	}
	return out, nil
}
