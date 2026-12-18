package scaffold

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
)

var emptyInventory = map[string]any{
	"apiVersion": "v1", "kind": "ConfigMap",
	"metadata": map[string]any{"name": "chomage-inventory"},
	"data":     map[string]any{"services": ""},
}

func assertDocument(t *testing.T, data []byte, expected map[string]any) {
	t.Helper()
	var got map[string]any
	d := yaml.NewDecoder(bytes.NewReader(data))
	if err := d.Decode(&got); err != nil || !reflect.DeepEqual(got, expected) || d.Decode(new(any)) != io.EOF {
		t.Fatal("expected a single document with exactly the declared metadata and data")
	}
}

func assertStarter(t *testing.T, dir string) {
	t.Helper()
	if git(t, dir, "ls-tree", "-r", "--name-only", "HEAD", "deploy") != "deploy/inventory.yaml\ndeploy/kustomization.yaml" {
		t.Fatal("initial commit should contain only the inventory and its Kustomization in deploy")
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, "deploy", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	assertDocument(t, read("inventory.yaml"), emptyInventory)
	assertDocument(t, read("kustomization.yaml"), map[string]any{
		"apiVersion": "kustomize.config.k8s.io/v1beta1", "kind": "Kustomization",
		"resources": []any{"inventory.yaml"},
	})
}

func TestNativeKustomize(t *testing.T) {
	kubectl, err := exec.LookPath("kubectl")
	if errors.Is(err, exec.ErrNotFound) {
		t.Skip("kubectl is optional for the native Kustomize smoke test")
	}
	if err != nil {
		t.Fatal(err)
	}
	f := fresh(t)
	t.Setenv("KUBECONFIG", os.DevNull)
	if err := f.run(t, "", nil, "--non-interactive", "--repository", httpsRepo, f.dir); err != nil {
		t.Fatal(err)
	}
	build := func() []byte {
		cmd := exec.CommandContext(t.Context(), kubectl, "kustomize", "deploy")
		cmd.Dir = f.dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	assertDocument(t, build(), emptyInventory)

	// A prepared Kustomization can consume the optional example using native
	// replacements. It must not emit a chomage.dev/v1 object to the cluster.
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(filepath.Join(f.dir, "examples/welcome.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write("resources/services/welcome.yaml", b)
	write(intent.ServiceIndex, []byte(`apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
commonAnnotations:
  config.kubernetes.io/local-config: "true"
resources:
  - welcome.yaml
`))
	write("deploy/kustomization.yaml", []byte(`apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - inventory.yaml
  - ../resources/services
replacements:
  - source:
      group: chomage.dev
      version: v1
      kind: Service
      name: welcome
      fieldPath: metadata.name
    targets:
      - select:
          kind: ConfigMap
          name: chomage-inventory
        fieldPaths: [data.services]
`))
	assertDocument(t, build(), map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "chomage-inventory"},
		"data":     map[string]any{"services": "welcome"},
	})
	f.assertOffline(t)
}

func TestImportRefusesApplicationLoss(t *testing.T) {
	for _, state := range []string{"deploy", "dangling-deploy", "local-index", "unlisted-input", "missing-deploy"} {
		t.Run(state, func(t *testing.T) {
			f := fresh(t)
			b, err := os.ReadFile("../../../examples/chomage.yaml")
			if err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(f.root, intent.RootFile)
			switch state {
			case "deploy":
				err = os.Mkdir(filepath.Join(f.root, "deploy"), 0700)
			case "dangling-deploy":
				err = os.Symlink("missing", filepath.Join(f.root, "deploy"))
			case "local-index", "unlisted-input":
				src = filepath.Join(f.root, "inline.yaml")
				p := filepath.Join(f.root, intent.ServiceIndex)
				if state == "unlisted-input" {
					p = filepath.Join(f.root, "resources/services/welcome.yaml")
				}
				if err = os.MkdirAll(filepath.Dir(p), 0700); err == nil {
					err = os.WriteFile(p, []byte("resources: [welcome.yaml]\n"), 0600)
				}
			case "missing-deploy":
				b = append(b, []byte("\ngitops:\n  repository: "+sshRepo+"\n  branch: main\n  syncNamespace: chomage-sync\n  workloadNamespace: chomage-apps\nservices: {}\n")...)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(src, b, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = intent.Load(src); err != nil {
				t.Fatal("expected a valid source configuration", err)
			}
			if err = f.run(t, "", nil, "--from", src, "--repository", httpsRepo, "--non-interactive", "--push", f.dir); err == nil {
				t.Fatal("conversion would discard application state")
			}
			if _, err := os.Lstat(f.dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unsafe conversion created a destination")
			}
			f.assertOffline(t)
		})
	}
}
