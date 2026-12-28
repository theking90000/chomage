package git_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	gogit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing/object"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/git"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/runner"
)

const beacon = `apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: beacon
spec:
  provisioning:
    ssh: {address: 192.0.2.1, key: token, hostKey: example}
`

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Use a real repository with an uncommitted worktree independent of its branch.
func repository(t *testing.T) (git.Reconciler, func(string, string)) {
	t.Helper()
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	check(t, err)
	work, err := repo.Worktree()
	check(t, err)
	check(t, os.Mkdir(filepath.Join(dir, "inventory"), 0700))
	source := git.Reconciler{Name: "infra", URL: dir, Branch: "master"}
	return source, func(file, contents string) {
		t.Helper()
		if contents == "" {
			_, err = work.Remove(file)
		} else {
			check(t, os.WriteFile(filepath.Join(dir, file), []byte(contents), 0600))
			_, err = work.Add(file)
		}
		check(t, err)
		_, err = work.Commit("Update declarations", &gogit.CommitOptions{
			Author: &object.Signature{Name: "Test", Email: "test@example.invalid", When: time.Now()},
		})
		check(t, err)
	}
}

type observer struct{ env resources.Environment }

func (i *observer) Reconcile(ctx context.Context) (base.Result, error) {
	i.env, _ = base.EnvironmentFrom[resources.Environment](ctx)
	return base.Result{State: base.Converged}, nil
}

func TestPublishRevision(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	source, commit := repository(t)
	const file = "inventory/declarations.yaml"
	key, err := age.GenerateHybridIdentity()
	check(t, err)
	ref := credentials.Ref{Name: "token"}
	value := []byte("private value")
	encrypted, err := credentials.Seal(ctx, ref, value, key.Recipient())
	check(t, err)
	credential := `---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: token}
spec:
  encrypted: ` + encrypted + "\n"
	commit("README.md", "ignored: [")
	commit(file, beacon+credential)

	var host server.Reconciler
	defer host.Destroy()
	var inventory observer
	root := base.WithEnvironment(ctx, compose.Group{machine.New(), credentials.New(), &source, &inventory})
	pass := func(want base.State) {
		t.Helper()
		got, err := host.Reconcile(root)
		if err != nil || got.State != want {
			t.Fatalf("want %v, got %+v, %v", want, got, err)
		}
	}
	result, err := runner.Run(root, &host)
	check(t, err)
	if result.State != base.Converged {
		t.Fatalf("initial publication: %+v", result)
	}
	got, err := credentials.Resolve(base.WithEnvironment(ctx, inventory.env), ref, key)
	check(t, err)
	if !bytes.Equal(got, value) {
		t.Fatal("encrypted Credential changed in transit")
	}
	clear(got)
	api, err := resources.Client(inventory.env)
	check(t, err)
	machines := api.Resource(machine.Machines)
	read := func() *unstructured.Unstructured {
		t.Helper()
		obj, err := machines.Get(ctx, "beacon", metav1.GetOptions{})
		check(t, err)
		return obj
	}
	version := read().GetResourceVersion()
	check(t, os.WriteFile(filepath.Join(source.URL, file), []byte("dirty: ["), 0600))
	pass(base.Converged)
	if read().GetResourceVersion() != version {
		t.Fatal("unchanged declarations caused a write")
	}

	// Changing the live object must trigger repair even at the same commit.
	obj := read()
	check(t, unstructured.SetNestedField(obj.Object, "192.0.2.2", "spec", "provisioning", "ssh", "address"))
	_, err = machines.Update(ctx, obj, metav1.UpdateOptions{FieldManager: "editor"})
	check(t, err)
	pass(base.Pending)
	pass(base.Converged)
	if addr, _, _ := unstructured.NestedString(read().Object, "spec", "provisioning", "ssh", "address"); addr != "192.0.2.1" {
		t.Fatal("drift survived")
	}

	version = read().GetResourceVersion()
	source.Name = "other"
	pass(base.Blocked)
	source.Name = "infra"
	changed := strings.ReplaceAll(beacon, "192.0.2.1", "192.0.2.3")
	commit(file, changed+"---\nkind: [private value")
	if _, err := host.Reconcile(root); err == nil || strings.Contains(err.Error(), "private value") {
		t.Fatal("malformed source must fail without disclosing contents")
	}
	commit(file, changed+"---\n"+beacon)
	if _, err := host.Reconcile(root); err == nil {
		t.Fatal("duplicate declarations must fail before publication")
	}
	commit(file, changed+strings.Replace(credential, encrypted, "private value", 1))
	pass(base.Blocked)
	source.Branch = "missing"
	if _, err := host.Reconcile(root); err == nil {
		t.Fatal("unavailable source reported success")
	}
	source.Branch = "master"
	if read().GetResourceVersion() != version {
		t.Fatal("another owner or invalid revision changed a resource")
	}
	commit(file, changed+"---\napiVersion: unknown.example.org/v1\nkind: Unknown\nmetadata: {name: test}\n")
	pass(base.Pending)
	pass(base.Blocked)
	preserved, err := credentials.Resolve(base.WithEnvironment(ctx, inventory.env), ref, key)
	defer clear(preserved)
	if err != nil || !bytes.Equal(preserved, value) {
		t.Fatal("an incomplete revision removed the previous Credential")
	}

	// No declaration of this kind remains. A fresh publisher must rediscover it.
	commit(file, changed)
	source = git.Reconciler{Name: source.Name, URL: source.URL, Branch: source.Branch}
	pass(base.Pending)
	pass(base.Converged)
	if addr, _, _ := unstructured.NestedString(read().Object, "spec", "provisioning", "ssh", "address"); addr != "192.0.2.3" {
		t.Fatal("new commit was not applied")
	}
	if _, err := credentials.Resolve(base.WithEnvironment(ctx, inventory.env), ref, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("omitted Credential still present or unreadable: %v", err)
	}

	// A file move preserves the resource.
	version = read().GetResourceVersion()
	commit("README.md", "")
	commit("root.yml", changed)
	commit(file, "")
	pass(base.Converged)
	if read().GetResourceVersion() != version {
		t.Fatal("moving an unchanged declaration caused a write")
	}

	// Removing the last tracked file must withdraw only this source's objects.
	for _, name := range []string{"foreign", "unmanaged"} {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"kind": "Machine", "apiVersion": "chomage.dev/v1",
			"metadata": map[string]any{"name": name}, "spec": map[string]any{},
		}}
		if name == "foreign" {
			obj.SetAnnotations(map[string]string{"chomage.dev/publisher": "other"})
		}
		_, err := machines.Create(ctx, obj, metav1.CreateOptions{})
		check(t, err)
	}
	obj = read()
	obj.SetFinalizers([]string{"example.org/hold"})
	_, err = machines.Update(ctx, obj, metav1.UpdateOptions{})
	check(t, err)

	commit("root.yml", "")
	pass(base.Pending)
	pass(base.Blocked)
	obj = read()
	if obj.GetDeletionTimestamp() == nil {
		t.Fatal("withdrawal did not request deletion")
	}
	obj.SetFinalizers(nil)
	_, err = machines.Update(ctx, obj, metav1.UpdateOptions{})
	check(t, err)
	pass(base.Converged)
	if _, err := machines.Get(ctx, "beacon", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected beacon to be gone, got %v", err)
	}
	for _, name := range []string{"foreign", "unmanaged"} {
		_, err := machines.Get(ctx, name, metav1.GetOptions{})
		check(t, err)
	}
}
