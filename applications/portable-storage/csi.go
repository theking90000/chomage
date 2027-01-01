package main

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

type server struct {
	csi.UnimplementedIdentityServer
	csi.UnimplementedControllerServer
	csi.UnimplementedNodeServer
	store
	node   string
	mounts sync.Mutex
}

func (*server) GetPluginInfo(context.Context, *csi.GetPluginInfoRequest) (*csi.GetPluginInfoResponse, error) {
	return &csi.GetPluginInfoResponse{Name: driver, VendorVersion: "0.1.0"}, nil
}
func (*server) GetPluginCapabilities(context.Context, *csi.GetPluginCapabilitiesRequest) (*csi.GetPluginCapabilitiesResponse, error) {
	r := &csi.GetPluginCapabilitiesResponse{}
	for _, t := range []csi.PluginCapability_Service_Type{csi.PluginCapability_Service_CONTROLLER_SERVICE, csi.PluginCapability_Service_VOLUME_ACCESSIBILITY_CONSTRAINTS} {
		r.Capabilities = append(r.Capabilities, &csi.PluginCapability{Type: &csi.PluginCapability_Service_{Service: &csi.PluginCapability_Service{Type: t}}})
	}
	return r, nil
}
func (*server) Probe(context.Context, *csi.ProbeRequest) (*csi.ProbeResponse, error) {
	return &csi.ProbeResponse{}, nil
}
func (*server) ControllerGetCapabilities(context.Context, *csi.ControllerGetCapabilitiesRequest) (*csi.ControllerGetCapabilitiesResponse, error) {
	r := &csi.ControllerGetCapabilitiesResponse{}
	for _, t := range []csi.ControllerServiceCapability_RPC_Type{csi.ControllerServiceCapability_RPC_CREATE_DELETE_VOLUME, csi.ControllerServiceCapability_RPC_PUBLISH_UNPUBLISH_VOLUME} {
		r.Capabilities = append(r.Capabilities, &csi.ControllerServiceCapability{Type: &csi.ControllerServiceCapability_Rpc{Rpc: &csi.ControllerServiceCapability_RPC{Type: t}}})
	}
	return r, nil
}
func supported(caps ...*csi.VolumeCapability) bool {
	for _, c := range caps {
		if c.GetMount() == nil || len(c.GetMount().MountFlags) > 0 || c.GetAccessMode().GetMode() != csi.VolumeCapability_AccessMode_SINGLE_NODE_WRITER {
			return false
		}
	}
	return len(caps) > 0
}
func retry(e error) error {
	if apierrors.IsNotFound(e) {
		return status.Error(codes.NotFound, "volume missing")
	}
	return status.Errorf(codes.Aborted, "%v", e)
}
func (s *server) CreateVolume(ctx context.Context, r *csi.CreateVolumeRequest) (*csi.CreateVolumeResponse, error) {
	if !supported(r.VolumeCapabilities...) || r.VolumeContentSource != nil || !idPattern.MatchString(r.Name) {
		return nil, status.Error(codes.InvalidArgument, "expected scheduler-reserved RWO filesystem volume")
	}
	v, err := s.load(ctx, r.Name)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "waiting for portable scheduler reservation")
	}
	if r.Parameters["class"] != v.Spec.Class || r.Parameters["csi.storage.k8s.io/pvc/name"] != v.Spec.Claim || r.Parameters["csi.storage.k8s.io/pvc/namespace"] != v.Spec.Namespace || v.DeletionTimestamp != nil {
		return nil, status.Error(codes.FailedPrecondition, "claim mismatch")
	}
	if v.Spec.Bytes < r.CapacityRange.GetRequiredBytes() || r.CapacityRange.GetLimitBytes() > 0 && v.Spec.Bytes > r.CapacityRange.GetLimitBytes() {
		return nil, status.Error(codes.AlreadyExists, "incompatible capacity")
	}
	// Do not echo the initially selected node as a permanent accessible topology.
	return &csi.CreateVolumeResponse{Volume: &csi.Volume{VolumeId: v.Name, CapacityBytes: v.Spec.Bytes}}, nil
}
func (s *server) DeleteVolume(ctx context.Context, r *csi.DeleteVolumeRequest) (*csi.DeleteVolumeResponse, error) {
	_, err := s.load(ctx, r.VolumeId)
	if apierrors.IsNotFound(err) {
		return &csi.DeleteVolumeResponse{}, nil
	}
	if err != nil {
		return nil, retry(err)
	}
	return nil, status.Error(codes.FailedPrecondition, "retained volume requires administrative recovery or retirement")
}
func (s *server) ValidateVolumeCapabilities(ctx context.Context, r *csi.ValidateVolumeCapabilitiesRequest) (*csi.ValidateVolumeCapabilitiesResponse, error) {
	if _, err := s.load(ctx, r.VolumeId); err != nil {
		return nil, retry(err)
	}
	out := &csi.ValidateVolumeCapabilitiesResponse{}
	if supported(r.VolumeCapabilities...) {
		out.Confirmed = &csi.ValidateVolumeCapabilitiesResponse_Confirmed{VolumeCapabilities: r.VolumeCapabilities}
	}
	return out, nil
}
func (s *server) ControllerPublishVolume(ctx context.Context, r *csi.ControllerPublishVolumeRequest) (*csi.ControllerPublishVolumeResponse, error) {
	if !supported(r.VolumeCapability) || r.NodeId == "" {
		return nil, status.Error(codes.InvalidArgument, "unsupported attachment")
	}
	v, err := s.load(ctx, r.VolumeId)
	if err != nil {
		return nil, retry(err)
	}
	x := &v.State
	if v.DeletionTimestamp != nil || x.Placement.Node != r.NodeId || !x.allows(r.NodeId) {
		return nil, status.Error(codes.FailedPrecondition, "placement unavailable")
	}
	if err = s.hold(ctx, v); err != nil {
		return nil, retry(err)
	}
	switch x.Phase {
	case "Reserved":
		if len(x.Reservations) == 0 {
			return nil, status.Error(codes.Aborted, "missing scheduling reservation")
		}
		x.Phase = "Attaching"
		if err = s.save(ctx, v); err != nil {
			return nil, retry(err)
		}
		fallthrough
	case "Attaching":
		return nil, status.Error(codes.Aborted, "waiting for verified data")
	case "Idle":
		x.Phase = "Attached"
		x.Idle = 0
		if err = s.save(ctx, v); err != nil {
			return nil, retry(err)
		}
	}
	return &csi.ControllerPublishVolumeResponse{PublishContext: map[string]string{"generation": strconv.FormatInt(x.Placement.Epoch, 10)}}, nil
}
func (s *server) ControllerUnpublishVolume(ctx context.Context, r *csi.ControllerUnpublishVolumeRequest) (*csi.ControllerUnpublishVolumeResponse, error) {
	done := &csi.ControllerUnpublishVolumeResponse{}
	v, err := s.load(ctx, r.VolumeId)
	if apierrors.IsNotFound(err) {
		return done, nil
	}
	if err != nil {
		return nil, retry(err)
	}
	x := &v.State
	if x.Placement.Node != r.NodeId || x.Phase == "Detached" || x.Phase == "Reserved" || x.Phase == "Idle" || x.Phase == "Detaching" {
		return done, nil
	}
	if x.Lost != 0 || x.Staged || len(x.Mounts) > 0 || x.Phase != "Attached" {
		return nil, retry(fmt.Errorf("waiting for confirmed node release"))
	}
	x.Phase = "Idle"
	x.Idle = time.Now().Unix()
	if err = s.save(ctx, v); err != nil {
		return nil, retry(err)
	}
	return done, nil
}
func (s *server) NodeGetInfo(context.Context, *csi.NodeGetInfoRequest) (*csi.NodeGetInfoResponse, error) {
	return &csi.NodeGetInfoResponse{NodeId: s.node, AccessibleTopology: &csi.Topology{Segments: map[string]string{driver + "/enabled": "true"}}}, nil
}
func (*server) NodeGetCapabilities(context.Context, *csi.NodeGetCapabilitiesRequest) (*csi.NodeGetCapabilitiesResponse, error) {
	return &csi.NodeGetCapabilitiesResponse{Capabilities: []*csi.NodeServiceCapability{{Type: &csi.NodeServiceCapability_Rpc{Rpc: &csi.NodeServiceCapability_RPC{Type: csi.NodeServiceCapability_RPC_STAGE_UNSTAGE_VOLUME}}}}}, nil
}
