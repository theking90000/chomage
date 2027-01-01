// Package storagepool maintains Talos directory and existing partition volumes.
package storagepool

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/client"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/workqueue"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos"
)

// Watches tracks intent and withdrawal, ignoring status-only updates.
func Watches() []controller.Watch {
	return []controller.Watch{
		{Resource: pools, Revision: func(obj *u.Unstructured) string {
			return fmt.Sprintf("%d/%t/%t/%t", obj.GetGeneration(), obj.GetDeletionTimestamp() != nil, slices.Contains(obj.GetFinalizers(), finalizer), inUse(obj))
		}},
		{Resource: machine.Machines, Revision: func(obj *u.Unstructured) string {
			return strconv.FormatBool(obj.GetDeletionTimestamp() != nil)
		}},
	}
}

//go:embed crds/*.yaml
var definitions embed.FS

var pools = schema.GroupVersionResource{Group: "storage.chomage.dev", Version: "v1", Resource: "storagepools"}

const finalizer = "storage.chomage.dev/mount"

func Resources() base.Reconciler { return resources.Definitions(definitions) }
func New() base.Reconciler       { return compose.Sequential{Resources(), kubernetes.Reconciler(reconcile)} }

type machineAPI interface {
	MachineConfiguration(context.Context, string) ([]byte, string, error)
	StorageState(context.Context, talos.StorageVolume) (talos.StorageState, error)
	Apply(context.Context, []byte, talos.ApplyMode, bool) error
}

func field(obj *u.Unstructured, path ...string) string {
	s, _, _ := u.NestedString(obj.Object, path...)
	return s
}

func reconcile(ctx context.Context, k dynamic.Interface) (base.Result, error) {
	list, err := k.Resource(pools).List(ctx, meta.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	if len(list.Items) == 0 {
		return base.Result{State: base.Converged}, nil
	}
	api, err := talos.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	defer api.Close()
	return syncPools(ctx, k, api, list.Items)
}

func syncPools(ctx context.Context, k dynamic.Interface, api machineAPI, items []u.Unstructured) (base.Result, error) {
	// Use a single configuration writer and timeout per host. A disconnected
	// machine must not consume the entire round for every one of its pools.
	byHost := map[string][]int{}
	for i := range items {
		host := field(&items[i], "spec", "machine")
		byHost[host] = append(byHost[host], i)
	}
	groups := slices.Collect(maps.Values(byHost))
	results := make([]base.Result, len(items))
	failures := make([]error, len(items))
	workqueue.ParallelizeUntil(ctx, 4, len(groups), func(group int) {
		indices := groups[group]
		rand.Shuffle(len(indices), func(i, j int) { indices[i], indices[j] = indices[j], indices[i] })
		target, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for _, i := range indices {
			obj := items[i].DeepCopy()
			if obj.GetDeletionTimestamp() != nil && !slices.Contains(obj.GetFinalizers(), finalizer) {
				results[i].State = base.Converged
				continue
			}
			result, err := syncPool(ctx, target, k, api, obj, items)
			if err != nil {
				failures[i] = fmt.Errorf("StoragePool/%s: %w", obj.GetName(), err)
			}
			results[i] = result
		}
	})
	return compose.Merge(results...), errors.Join(ctx.Err(), errors.Join(failures...))
}

type observation struct {
	hardware        string
	volume          talos.StorageVolume
	state           talos.StorageState
	reason, message string
}

func (v *observation) outcome(reason, message string) error {
	v.reason, v.message = reason, message
	return nil
}

// A consumer must register its hold before using a pool. Kubernetes prevents
// new finalizers once deletion begins. Keep the Talos mount until all drain.
func inUse(obj *u.Unstructured) bool {
	return slices.ContainsFunc(obj.GetFinalizers(), func(f string) bool { return strings.HasPrefix(f, "storage.chomage.dev/consumer-") })
}

func syncPool(ctx, target context.Context, k dynamic.Interface, api machineAPI, obj *u.Unstructured, items []u.Unstructured) (base.Result, error) {
	readOnly, _, _ := u.NestedBool(obj.Object, "spec", "readOnly")
	v := observation{
		hardware: field(obj, "status", "hardwareUUID"),
		volume: talos.StorageVolume{
			Name:           obj.GetName(),
			PartitionUUID:  field(obj, "spec", "existing", "partitionUUID"),
			FilesystemUUID: field(obj, "status", "filesystemUUID"),
			ReadOnly:       readOnly,
		},
	}
	// Keep the outer context available to report a node timeout.
	err := v.observe(target, k, api, obj, items)
	if err != nil {
		v.reason = "ObservationFailed"
		v.message = err.Error()
	}
	switch v.reason {
	case "Claim", "Release":
		fs := obj.GetFinalizers()
		if v.reason == "Claim" {
			fs = append(fs, finalizer)
		} else {
			fs = slices.DeleteFunc(fs, func(f string) bool { return f == finalizer })
		}
		obj.SetFinalizers(fs)
		_, err = k.Resource(pools).Update(ctx, obj, meta.UpdateOptions{})
		return base.Result{State: base.Pending}, err
	}
	status := v.status(obj)
	if !reflect.DeepEqual(status, obj.Object["status"]) {
		obj.Object["status"] = status
		_, writeErr := k.Resource(pools).UpdateStatus(ctx, obj, meta.UpdateOptions{})
		return base.Result{State: base.Pending}, errors.Join(err, writeErr)
	}
	if v.reason == "Mounted" {
		return base.Result{State: base.Converged}, nil
	}
	state := base.Blocked
	if v.reason == "Applied" {
		state = base.Pending
	}
	return base.Result{State: state, Message: "StoragePool/" + obj.GetName() + ": " + v.message}, err
}

func (v *observation) status(obj *u.Unstructured) map[string]any {
	result := map[string]any{}
	if v.hardware != "" {
		result["hardwareUUID"] = v.hardware
	}
	if v.volume.FilesystemUUID != "" {
		result["filesystemUUID"] = v.volume.FilesystemUUID
	}
	ready := "False"
	if v.reason == "ObservationFailed" {
		ready = "Unknown"
	}
	// The immutable pool name determines the drain path even after a
	// controller restart. PoolInUse is not evidence that the disk is mounted.
	if v.reason == "PoolInUse" {
		result["mountPath"] = v.volume.MountPath()
	}
	if v.reason == "Mounted" {
		ready = "True"
		result["mountPath"] = v.volume.MountPath()
		result["filesystem"] = v.state.Filesystem
		result["capacity"] = strconv.FormatUint(v.state.Size, 10)
	}
	transition := time.Now().UTC().Format(time.RFC3339)
	previous, _, _ := u.NestedSlice(obj.Object, "status", "conditions")
	for _, entry := range previous {
		c, _ := entry.(map[string]any)
		if c["type"] == "Ready" && c["status"] == ready {
			if t, ok := c["lastTransitionTime"].(string); ok {
				transition = t
			}
		}
	}
	result["conditions"] = []any{map[string]any{
		"type": "Ready", "status": ready, "reason": v.reason, "message": v.message,
		"lastTransitionTime": transition, "observedGeneration": obj.GetGeneration(),
	}}
	return result
}

func duplicate(items []u.Unstructured, obj *u.Unstructured) bool {
	if field(obj, "spec", "existing", "partitionUUID") == "" {
		return false
	}
	for i := range items {
		other := &items[i]
		if other.GetUID() != obj.GetUID() &&
			field(other, "spec", "machine") == field(obj, "spec", "machine") &&
			field(other, "spec", "existing", "partitionUUID") == field(obj, "spec", "existing", "partitionUUID") {
			return true
		}
	}
	return false
}

func (v *observation) observe(ctx context.Context, k dynamic.Interface, api machineAPI, obj *u.Unstructured, items []u.Unstructured) error {
	p := &v.volume
	host := field(obj, "spec", "machine")
	deleting := obj.GetDeletionTimestamp() != nil
	owned := slices.Contains(obj.GetFinalizers(), finalizer)
	if deleting && inUse(obj) {
		return v.outcome("PoolInUse", "Waiting for storage consumers to release the mount.")
	}
	system, hasSystem, sysErr := u.NestedMap(obj.Object, "spec", "system")
	_, hasExisting, existingErr := u.NestedMap(obj.Object, "spec", "existing")
	p.System = hasSystem
	if sysErr != nil || existingErr != nil || hasSystem == hasExisting ||
		hasSystem && (len(system) != 0 || p.ReadOnly || len(p.Name) > 34) ||
		hasExisting && !talos.ValidUUID(p.PartitionUUID) {
		return v.outcome("InvalidSpec", "Choose a system directory or an existing partition with a valid UUID.")
	}
	if obj.GetUID() == "" || len(validation.IsDNS1123Label(p.Name)) != 0 || len(validation.IsDNS1123Subdomain(host)) != 0 {
		return v.outcome("InvalidSpec", "Check the machine and pool name.")
	}
	if !deleting {
		if duplicate(items, obj) {
			return v.outcome("DuplicatePartition", "Multiple pools select this partition on this machine.")
		}
		m, err := k.Resource(machine.Machines).Get(ctx, host, meta.GetOptions{})
		if err != nil {
			return fmt.Errorf("read Machine/%s: %w", host, err)
		}
		if m.GetDeletionTimestamp() != nil {
			return v.outcome("MachineDeleting", "The selected machine is being deleted.")
		}
	}
	ip, err := kubernetes.InternalIP(ctx, k, host)
	if err != nil {
		return fmt.Errorf("resolve Node/%s: %w", host, err)
	}
	ctx = client.WithNode(ctx, ip)
	current, id, err := api.MachineConfiguration(ctx, host)
	if err != nil {
		return err
	}
	defer clear(current)
	if !talos.ValidUUID(id) || (owned || v.hardware != "") && id != v.hardware || owned && !talos.ValidUUID(p.FilesystemUUID) {
		return v.outcome("IdentityMismatch", "The recorded machine or filesystem identity is missing or changed.")
	}
	state, err := api.StorageState(ctx, *p)
	if err != nil {
		return err
	}
	v.state = state
	if !deleting {
		switch {
		case state.Ambiguous:
			return v.outcome("AmbiguousPartition", "More than one partition has this UUID.")
		case state.Protected:
			return v.outcome("ProtectedDisk", "Existing partitions must be on a separate data disk.")
		case state.Occupied:
			return v.outcome("VolumeInUse", "Another volume uses this partition or mount path.")
		case state.Size == 0:
			return v.outcome("PartitionMissing", "The selected partition is not present.")
		case !talos.ValidUUID(state.FilesystemUUID) || !slices.Contains([]string{"ext4", "xfs", "btrfs"}, state.Filesystem):
			return v.outcome("UnsupportedFilesystem", "Expected an existing ext4, XFS or Btrfs filesystem with a UUID.")
		case p.FilesystemUUID != "" && state.FilesystemUUID != p.FilesystemUUID:
			return v.outcome("FilesystemMismatch", "The filesystem UUID differs from the original.")
		}
		if !owned && (v.hardware == "" || p.FilesystemUUID == "") {
			v.hardware = id
			p.FilesystemUUID = state.FilesystemUUID
			return v.outcome("Identified", "Recorded machine and filesystem identities.")
		}
	}
	change, err := talos.EditStorageVolume(current, *p, deleting)
	if err != nil {
		return v.outcome("ConfigurationConflict", err.Error())
	}
	if change == nil {
		switch {
		// Talos destroys MountStatus before unmounting. A busy mount
		// keeps its VolumeStatus until the unmount succeeds.
		case deleting && (state.MountPresent || state.VolumePresent):
			return v.outcome("Unmounting", "Waiting for Talos to remove the mount.")
		case deleting:
			return v.outcome("Release", "")
		case !owned:
			return v.outcome("ConfigurationConflict", "A pre-existing Talos document already uses this name.")
		case !state.Mounted:
			return v.outcome("WaitingForMount", "Waiting for the expected Talos mount.")
		default:
			return v.outcome("Mounted", "Talos reports the expected filesystem mounted.")
		}
	}
	defer clear(change)
	if err := api.Apply(ctx, change, talos.NoReboot, true); err != nil {
		return fmt.Errorf("preview Talos mount: %w", err)
	}
	if !owned {
		return v.outcome("Claim", "")
	}
	live, err := k.Resource(pools).Get(ctx, obj.GetName(), meta.GetOptions{})
	if err != nil {
		return err
	}
	if live.GetResourceVersion() != obj.GetResourceVersion() || live.GetUID() != obj.GetUID() {
		return errors.New("StoragePool changed during preview")
	}
	if !deleting {
		list, err := k.Resource(pools).List(ctx, meta.ListOptions{})
		if err != nil {
			return err
		}
		if duplicate(list.Items, obj) {
			return v.outcome("DuplicatePartition", "Multiple pools select this partition on this machine.")
		}
	}
	latest, latestID, err := api.MachineConfiguration(ctx, host)
	if err != nil {
		return err
	}
	defer clear(latest)
	if latestID != id || !bytes.Equal(current, latest) {
		return errors.New("Talos machine or configuration changed during preview")
	}
	now, err := api.StorageState(ctx, *p)
	if err != nil {
		return err
	}
	if now != state {
		return errors.New("partition or mount changed during preview")
	}
	if err := api.Apply(ctx, change, talos.NoReboot, false); err != nil {
		return fmt.Errorf("apply Talos mount: %w", err)
	}
	return v.outcome("Applied", "Waiting for Talos configuration readback.")
}
