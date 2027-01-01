package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/container-storage-interface/spec/lib/go/csi"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"os"
	"path/filepath"
	"strings"
)

func mountID(dir string) (uint64, error) {
	var st unix.Statx_t
	err := unix.Statx(unix.AT_FDCWD, dir, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID|unix.STATX_TYPE, &st)
	if err != nil {
		return 0, err
	}
	if st.Mask&unix.STATX_MNT_ID == 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return 0, errors.New("expected directory with mount identity")
	}
	return st.Mnt_id, nil
}
func mounted(dir string) (bool, error) {
	a, err := mountID(dir)
	if err != nil {
		return false, err
	}
	b, err := mountID(filepath.Dir(dir))
	return a != b, err
}
func safeTarget(dir string, stage bool) bool {
	prefix := "/var/lib/kubelet/pods/"
	suffix := "/mount"
	if stage {
		prefix = "/var/lib/kubelet/plugins/kubernetes.io/csi/"
		suffix = "/globalmount"
	}
	return filepath.Clean(dir) == dir && strings.HasPrefix(dir, prefix) && strings.HasSuffix(dir, suffix)
}
func same(a, b string) bool {
	x, e := os.Stat(a)
	y, f := os.Stat(b)
	return e == nil && f == nil && os.SameFile(x, y)
}
func bind(source, target string, ro bool) error {
	if err := os.MkdirAll(target, 0750); err != nil {
		return err
	}
	dest, err := filepath.EvalSymlinks(target)
	if err != nil || dest != target {
		return errors.New("invalid target")
	}
	ok, err := mounted(target)
	if err != nil {
		return err
	}
	if ok && !same(source, target) {
		return errors.New("different volume already mounted")
	}
	if !ok {
		if err = unix.Mount(source, target, "", unix.MS_BIND, ""); err != nil {
			return err
		}
	}
	if ro {
		if err = unix.Mount("", target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
			if !ok {
				_ = unix.Unmount(target, 0)
			}
			return err
		}
	}
	return nil
}
func unmount(target string) error {
	ok, err := mounted(target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if ok {
		if err = unix.Unmount(target, 0); err != nil {
			return err
		}
	}
	err = os.Remove(target)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (s *server) authorize(ctx context.Context, id, epoch string) (*volume, string, error) {
	v, err := s.load(ctx, id)
	if err != nil {
		return nil, "", retry(err)
	}
	x := v.State
	if v.DeletionTimestamp != nil || x.Phase != "Attached" || x.Lost != 0 || x.Placement.Node != s.node || fmt.Sprint(x.Placement.Epoch) != epoch {
		return nil, "", status.Error(codes.FailedPrecondition, "stale placement")
	}
	dir, err := s.directory(ctx, v, x.Placement, false)
	if err != nil {
		return nil, "", retry(err)
	}
	return v, dir, nil
}

// Record intent before the mount. A failed operation can leave a conservative
// hold, but a crash must never advertise an active writer as detached.
func (s *server) NodeStageVolume(ctx context.Context, r *csi.NodeStageVolumeRequest) (*csi.NodeStageVolumeResponse, error) {
	s.mounts.Lock()
	defer s.mounts.Unlock()
	if !safeTarget(r.StagingTargetPath, true) || !supported(r.VolumeCapability) {
		return nil, status.Error(codes.InvalidArgument, "invalid staging request")
	}
	v, dir, err := s.authorize(ctx, r.VolumeId, r.PublishContext["generation"])
	if err != nil {
		return nil, err
	}
	if !v.State.Staged || v.State.StagePath == "" {
		v.State.StagePath = r.StagingTargetPath
		v.State.Staged = true
		if err = s.save(ctx, v); err != nil {
			return nil, retry(err)
		}
	}
	if err = bind(dir, r.StagingTargetPath, false); err != nil {
		return nil, retry(err)
	}
	return &csi.NodeStageVolumeResponse{}, nil
}
func (s *server) NodePublishVolume(ctx context.Context, r *csi.NodePublishVolumeRequest) (*csi.NodePublishVolumeResponse, error) {
	s.mounts.Lock()
	defer s.mounts.Unlock()
	uid := r.VolumeContext["csi.storage.k8s.io/pod.uid"]
	if uid == "" || !safeTarget(r.TargetPath, false) || !safeTarget(r.StagingTargetPath, true) || !supported(r.VolumeCapability) {
		return nil, status.Error(codes.InvalidArgument, "invalid publish request")
	}
	v, dir, err := s.authorize(ctx, r.VolumeId, r.PublishContext["generation"])
	if err != nil {
		return nil, err
	}
	x := &v.State
	if !x.Staged || !same(dir, r.StagingTargetPath) || r.VolumeContext["csi.storage.k8s.io/pod.namespace"] != v.Spec.Namespace {
		return nil, status.Error(codes.FailedPrecondition, "invalid stage or namespace")
	}
	if x.Mounts[r.TargetPath] != uid {
		if _, ok := x.Reservations[uid]; !ok {
			return nil, status.Error(codes.FailedPrecondition, "missing Pod reservation")
		}
		if x.Mounts == nil {
			x.Mounts = map[string]string{}
		}
		x.Mounts[r.TargetPath] = uid
		if err = s.save(ctx, v); err != nil {
			return nil, retry(err)
		}
	}
	if err = bind(dir, r.TargetPath, r.Readonly); err != nil {
		return nil, retry(err)
	}
	return &csi.NodePublishVolumeResponse{}, nil
}
func (s *server) NodeUnpublishVolume(ctx context.Context, r *csi.NodeUnpublishVolumeRequest) (*csi.NodeUnpublishVolumeResponse, error) {
	s.mounts.Lock()
	defer s.mounts.Unlock()
	if !safeTarget(r.TargetPath, false) {
		return nil, status.Error(codes.InvalidArgument, "invalid target")
	}
	if err := unmount(r.TargetPath); err != nil {
		return nil, retry(err)
	}
	v, err := s.load(ctx, r.VolumeId)
	if err != nil {
		return nil, retry(err)
	}
	if v.State.Placement.Node == s.node && v.State.Mounts[r.TargetPath] != "" {
		delete(v.State.Mounts, r.TargetPath)
		if err = s.save(ctx, v); err != nil {
			return nil, retry(err)
		}
	}
	return &csi.NodeUnpublishVolumeResponse{}, nil
}
func (s *server) NodeUnstageVolume(ctx context.Context, r *csi.NodeUnstageVolumeRequest) (*csi.NodeUnstageVolumeResponse, error) {
	s.mounts.Lock()
	defer s.mounts.Unlock()
	if !safeTarget(r.StagingTargetPath, true) {
		return nil, status.Error(codes.InvalidArgument, "invalid staging target")
	}
	v, err := s.load(ctx, r.VolumeId)
	if err != nil {
		return nil, retry(err)
	}
	current := v.State.Placement.Node == s.node && v.State.Staged
	if current && len(v.State.Mounts) > 0 {
		return nil, status.Error(codes.FailedPrecondition, "Pod mounts remain")
	}
	if err = unmount(r.StagingTargetPath); err != nil {
		return nil, retry(err)
	}
	if current {
		v.State.Staged = false
		v.State.StagePath = ""
		if err = s.save(ctx, v); err != nil {
			return nil, retry(err)
		}
	}
	return &csi.NodeUnstageVolumeResponse{}, nil
}

// Mount intent is persisted before bind. Observe under the same mutex as
// CSI callbacks and commit with resourceVersion. Unknown or still-mounted
// paths must retain their holds, including after process restart.
func (s *server) repairMounts(ctx context.Context, v *volume) (bool, error) {
	s.mounts.Lock()
	defer s.mounts.Unlock()
	x := &v.State
	changed := false
	absent := func(path string, stage bool) (bool, error) {
		if !safeTarget(path, stage) {
			return false, errors.New("invalid recorded mount path")
		}
		ok, err := mounted(path)
		if os.IsNotExist(err) {
			return true, nil
		}
		return !ok, err
	}
	for path := range x.Mounts {
		gone, err := absent(path, false)
		if err != nil {
			return false, err
		}
		if gone {
			delete(x.Mounts, path)
			changed = true
		}
	}
	if len(x.Mounts) == 0 && x.Staged && x.StagePath != "" {
		gone, err := absent(x.StagePath, true)
		if err != nil {
			return false, err
		}
		if gone {
			x.Staged = false
			x.StagePath = ""
			changed = true
		}
	}
	if changed {
		return true, s.save(ctx, v)
	}
	return false, nil
}
