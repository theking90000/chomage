package storagepool

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc/metadata"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
)

const (
	part     = "01234567-89ab-cdef-0123-456789abcdef"
	fs       = "abcdef01-1234-1234-1234-123456789abc"
	hardware = "fedcba98-7654-3210-fedc-ba9876543210"
	baseline = "apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: beacon\n"
)

type fields = map[string]any

func declaration() *u.Unstructured {
	return &u.Unstructured{Object: fields{"apiVersion": "storage.chomage.dev/v1", "kind": "StoragePool", "metadata": fields{"name": "media"}, "spec": fields{"machine": "beacon", "existing": fields{"partitionUUID": part}}}}
}

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := server.WithChild(t.Context(), compose.Group{Resources(), &inv})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if result, err := host.Reconcile(ctx); err != nil || result.State != want {
			t.Fatalf("%+v %v", result, err)
		}
	}
	k, err := resources.ClientFromContext(inv.ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := k.Resource(pools)
	for _, key := range []string{"machine", "existing", "partitionUUID", "name", "both", "readOnly", "long"} {
		o := declaration()
		switch key {
		case "both":
			o.Object["spec"].(fields)["system"] = fields{}
		case "readOnly":
			o.Object["spec"] = fields{"machine": "beacon", "system": fields{}, "readOnly": true}
		case "long":
			o.SetName(strings.Repeat("x", 35))
			o.Object["spec"] = fields{"machine": "beacon", "system": fields{}}
		case "name":
			o.SetName("bad.name")
		case "partitionUUID":
			o.Object["spec"].(fields)["existing"] = fields{"partitionUUID": "/dev/sda"}
		default:
			delete(o.Object["spec"].(fields), key)
		}
		if _, err := api.Create(ctx, o, meta.CreateOptions{}); !apierrors.IsInvalid(err) {
			t.Fatalf("%s: %v", key, err)
		}
	}
	sys := declaration()
	sys.SetName("data")
	sys.Object["spec"] = fields{"machine": "beacon", "system": fields{}}
	saved, err := api.Create(ctx, sys, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	saved.Object["spec"] = declaration().Object["spec"]
	if _, err := api.Update(ctx, saved, meta.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal("mutable source", err)
	}
	o, err := api.Create(ctx, declaration(), meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	o.Object["spec"].(fields)["machine"] = "other"
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatalf("mutable machine: %v", err)
	}
}

type hostAPI struct {
	data             []byte
	id               string
	disk             talos.StorageState
	writes, previews int
	drift            bool
}

func (h *hostAPI) MachineConfiguration(ctx context.Context, name string) ([]byte, string, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	if name != "beacon" || !slices.Equal(md.Get("node"), []string{"10.0.0.5"}) {
		return nil, "", errors.New("wrong node")
	}
	return bytes.Clone(h.data), h.id, nil
}
func (h *hostAPI) StorageState(_ context.Context, p talos.StorageVolume) (talos.StorageState, error) {
	if (p.System && p.PartitionUUID != "") || (!p.System && p.PartitionUUID != part) {
		return talos.StorageState{}, errors.New("wrong partition")
	}
	return h.disk, nil
}
func (h *hostAPI) Apply(_ context.Context, data []byte, mode talos.ApplyMode, dry bool) error {
	if mode != talos.NoReboot {
		return errors.New("unsafe mode")
	}
	if dry {
		h.previews++
		if h.drift {
			h.data = append(h.data, '\n')
		}
	} else {
		h.writes++
		h.data = bytes.Clone(data)
	}
	return nil
}

func setup() (*fake.FakeDynamicClient, *hostAPI) {
	o := declaration()
	o.SetUID("unique")
	node := &u.Unstructured{Object: fields{"apiVersion": "v1", "kind": "Node", "metadata": fields{"name": "beacon"}, "status": fields{"addresses": []any{fields{"type": "InternalIP", "address": "10.0.0.5"}}}}}
	machine := &u.Unstructured{Object: fields{"apiVersion": "chomage.dev/v1", "kind": "Machine", "metadata": fields{"name": "beacon"}, "spec": fields{}}}
	k := fake.NewSimpleDynamicClient(runtime.NewScheme(), o, node, machine)
	return k, &hostAPI{data: []byte(baseline), id: hardware, disk: talos.StorageState{Filesystem: "ext4", FilesystemUUID: fs, Size: 4096}}
}

func TestPoolLifecycle(t *testing.T) {
	t.Run("system", func(t *testing.T) { testPoolLifecycle(t, true) })
	t.Run("existing", func(t *testing.T) { testPoolLifecycle(t, false) })
}
func testPoolLifecycle(t *testing.T, system bool) {
	ctx := t.Context()
	k, h := setup()
	api := k.Resource(pools)
	get := func() *u.Unstructured {
		o, err := api.Get(ctx, "media", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if system {
		o := get()
		o.Object["spec"] = fields{"machine": "beacon", "system": fields{}}
		if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		other := o.DeepCopy()
		other.SetName("other")
		other.SetUID("different")
		if duplicate([]u.Unstructured{*other}, o) {
			t.Fatal("separate directories conflict")
		}
	}
	step := func(reason string, writes int) {
		t.Helper()
		_, err := syncPools(ctx, k, h, []u.Unstructured{*get()})
		o := get()
		conditions, _, _ := u.NestedSlice(o.Object, "status", "conditions")
		if (err != nil) != (reason == "ObservationFailed") || h.writes != writes || len(conditions) != 1 || conditions[0].(fields)["reason"] != reason {
			t.Fatalf("want %s, writes=%d, error=%v, status=%v", reason, h.writes, err, o.Object["status"])
		}
		if (field(o, "status", "mountPath") == "/var/mnt/media") != (reason == "Mounted" || reason == "PoolInUse") {
			t.Fatal(o)
		}
	}
	step("Identified", 0)
	if field(get(), "status", "hardwareUUID") != hardware || field(get(), "status", "filesystemUUID") != fs {
		t.Fatal("missing identities")
	}
	step("Identified", 0)
	if !slices.Contains(get().GetFinalizers(), finalizer) || h.previews != 1 {
		t.Fatal("missing claim after preview")
	}
	h.drift = true
	step("ObservationFailed", 0)
	h.drift = false
	step("Applied", 1)
	if system && (!bytes.Contains(h.data, []byte("volumeType: directory")) || bytes.Contains(h.data, []byte("provisioning"))) {
		t.Fatalf("expected a directory only: %s", h.data)
	}
	step("WaitingForMount", 1)
	h.disk.VolumePresent = true
	h.disk.MountPresent = true
	h.disk.Mounted = true
	step("Mounted", 1)
	k.ClearActions()
	step("Mounted", 1)
	for _, a := range k.Actions() {
		if a.GetVerb() != "get" {
			t.Fatal("write at convergence", a)
		}
	}
	original := h.disk
	h.disk = talos.StorageState{}
	step("PartitionMissing", 1)
	h.disk = original
	h.disk.FilesystemUUID = part
	step("FilesystemMismatch", 1)
	h.disk = original
	step("Mounted", 1)
	o := get()
	now := meta.Now()
	o.SetDeletionTimestamp(&now)
	o.SetFinalizers([]string{finalizer, "storage.chomage.dev/consumer-first", "storage.chomage.dev/consumer-second"})
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	step("PoolInUse", 1)
	o = get()
	o.SetFinalizers([]string{finalizer, "storage.chomage.dev/consumer-second"})
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	step("PoolInUse", 1)
	o = get()
	o.SetFinalizers([]string{finalizer})
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	h.id = part
	step("IdentityMismatch", 1)
	h.id = hardware
	step("Applied", 2)
	step("Unmounting", 2)
	if !slices.Contains(get().GetFinalizers(), finalizer) {
		t.Fatal("released while still mounted")
	}
	// The mount controller has removed MountStatus but is retrying a busy unmount.
	h.disk = talos.StorageState{VolumePresent: true}
	step("Unmounting", 2)
	if !slices.Contains(get().GetFinalizers(), finalizer) {
		t.Fatal("released before volume teardown completed")
	}
	h.disk = talos.StorageState{}
	step("Unmounting", 2)
	if slices.Contains(get().GetFinalizers(), finalizer) || bytes.Contains(h.data, []byte("VolumeConfig")) {
		t.Fatal("withdrawal incomplete")
	}
}

func TestUnsafePartition(t *testing.T) {
	for reason, disk := range map[string]talos.StorageState{
		"ProtectedDisk": {Protected: true}, "AmbiguousPartition": {Ambiguous: true}, "VolumeInUse": {Occupied: true}, "PartitionMissing": {}, "UnsupportedFilesystem": {Size: 4096},
	} {
		k, h := setup()
		h.disk = disk
		o, err := k.Resource(pools).Get(t.Context(), "media", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = syncPools(t.Context(), k, h, []u.Unstructured{*o}); err != nil {
			t.Fatal(err)
		}
		saved, _ := k.Resource(pools).Get(t.Context(), "media", meta.GetOptions{})
		conditions, _, _ := u.NestedSlice(saved.Object, "status", "conditions")
		if conditions[0].(fields)["reason"] != reason || h.previews+h.writes != 0 || len(saved.GetFinalizers()) > 0 {
			t.Fatal(reason, saved)
		}
	}
}

func TestConflictingDeclarations(t *testing.T) {
	ctx := t.Context()
	k, h := setup()
	api := k.Resource(pools)
	get := func() *u.Unstructured {
		o, err := api.Get(ctx, "media", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	other := declaration()
	other.SetName("second")
	other.SetUID("other")
	if _, err := api.Create(ctx, other, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := syncPools(ctx, k, h, []u.Unstructured{*get(), *other}); err != nil {
		t.Fatal(err)
	}
	assertBlocked := func(want string) {
		t.Helper()
		o := get()
		conditions, _, _ := u.NestedSlice(o.Object, "status", "conditions")
		if conditions[0].(fields)["reason"] != want || len(o.GetFinalizers()) != 0 || h.writes+h.previews != 0 {
			t.Fatal(o)
		}
	}
	assertBlocked("DuplicatePartition")
	if err := api.Delete(ctx, "second", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	config, err := talos.EditStorageVolume(h.data, talos.StorageVolume{Name: "media", PartitionUUID: part, FilesystemUUID: fs}, false)
	if err != nil {
		t.Fatal(err)
	}
	h.data = config
	for range 2 {
		if _, err := syncPools(ctx, k, h, []u.Unstructured{*get()}); err != nil {
			t.Fatal(err)
		}
	}
	assertBlocked("ConfigurationConflict")
}
