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
	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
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
func repository(t *testing.T) (git.Reconciler, func(string)) {
	t.Helper()
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	check(t, err)
	work, err := repo.Worktree()
	check(t, err)
	check(t, os.Mkdir(filepath.Join(dir, "inventory"), 0700))
	check(t, os.WriteFile(filepath.Join(dir, "other.yaml"), []byte("outside: ["), 0600))
	_, err = work.Add("other.yaml")
	check(t, err)
	source := git.Reconciler{Name: "infra", URL: dir, Branch: "master", Directory: "inventory"}
	return source, func(contents string) {
		t.Helper()
		const file = "inventory/declarations.yaml"
		check(t, os.WriteFile(filepath.Join(dir, file), []byte(contents), 0600))
		_, err := work.Add(file)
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
	commit(beacon + credential)

	var host server.Reconciler
	defer host.Destroy()
	var inventory observer
	// Git can run before its siblings publish the definitions.
	root := base.WithEnvironment(ctx, compose.Group{&source, machine.New(), credentials.New(), &inventory})
	pass := func(want base.State) {
		t.Helper()
		got, err := host.Reconcile(root)
		if err != nil || got.State != want {
			t.Fatalf("want %v, got %+v, %v", want, got, err)
		}
	}
	pass(base.Pending)
	pass(base.Pending)
	pass(base.Converged)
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
	check(t, os.WriteFile(filepath.Join(source.URL, "inventory/declarations.yaml"), []byte("dirty: ["), 0600))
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
	commit(changed + "---\nkind: [private value")
	if _, err := host.Reconcile(root); err == nil || strings.Contains(err.Error(), "private value") {
		t.Fatal("malformed source must fail without disclosing contents")
	}
	commit(changed + "---\n" + beacon)
	if _, err := host.Reconcile(root); err == nil {
		t.Fatal("duplicate declarations must fail before publication")
	}
	commit(changed + strings.Replace(credential, encrypted, "private value", 1))
	pass(base.Blocked)
	source.Branch = "missing"
	if _, err := host.Reconcile(root); err == nil {
		t.Fatal("unavailable source reported success")
	}
	source.Branch = "master"
	if read().GetResourceVersion() != version {
		t.Fatal("another owner or invalid revision changed a resource")
	}
	commit(changed + "---\napiVersion: unknown.example.org/v1\nkind: Unknown\nmetadata: {name: test}\n")
	pass(base.Pending)
	pass(base.Blocked)
	preserved, err := credentials.Resolve(base.WithEnvironment(ctx, inventory.env), ref, key)
	defer clear(preserved)
	if err != nil || !bytes.Equal(preserved, value) {
		t.Fatal("an incomplete revision removed the previous Credential")
	}

	// No declaration of this kind remains. A fresh publisher must rediscover it.
	commit(changed)
	source = git.Reconciler{Name: source.Name, URL: source.URL, Branch: source.Branch, Directory: source.Directory}
	pass(base.Pending)
	pass(base.Converged)
	if addr, _, _ := unstructured.NestedString(read().Object, "spec", "provisioning", "ssh", "address"); addr != "192.0.2.3" {
		t.Fatal("new commit was not applied")
	}
	if _, err := credentials.Resolve(base.WithEnvironment(ctx, inventory.env), ref, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("omitted Credential still present or unreadable: %v", err)
	}
}

func TestEmptyRevisionWithdrawsOnlyOwnedDeclarations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var host server.Reconciler
	defer host.Destroy()
	var inventory observer
	root := base.WithEnvironment(ctx, compose.Group{machine.New(), &inventory})
	got, err := runner.Run(root, &host)
	check(t, err)
	if got.State != base.Converged {
		t.Fatalf("inventory did not converge: %+v", got)
	}
	ctx = base.WithEnvironment(ctx, inventory.env)
	api, err := resources.Client(inventory.env)
	check(t, err)
	machines := api.Resource(machine.Machines)

	source, commit := repository(t)
	pass := func(want base.State) {
		t.Helper()
		got, err := source.Reconcile(ctx)
		if err != nil || got.State != want {
			t.Fatalf("want %v, got %+v, %v", want, got, err)
		}
	}
	commit(beacon)
	pass(base.Pending)
	pass(base.Converged)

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
	source.Directory = "unavailable"
	if _, err := source.Reconcile(ctx); err == nil {
		t.Fatal("missing source directory reported success")
	}
	source.Directory = "inventory"
	obj, err := machines.Get(ctx, "beacon", metav1.GetOptions{})
	check(t, err)
	obj.SetFinalizers([]string{"example.org/hold"})
	_, err = machines.Update(ctx, obj, metav1.UpdateOptions{})
	check(t, err)

	commit("# no declarations\n")
	pass(base.Pending)
	pass(base.Blocked)
	obj, err = machines.Get(ctx, "beacon", metav1.GetOptions{})
	check(t, err)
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
