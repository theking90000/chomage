package talos

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"slices"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/constants"
	"github.com/siderolabs/talos/pkg/machinery/resources/block"
	"github.com/siderolabs/talos/pkg/machinery/resources/etcd"
	"github.com/siderolabs/talos/pkg/machinery/resources/v1alpha1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// EtcdObservation describes the local member, including the roster returned
// by its own etcd server. Empty is positive evidence from a mounted volume.
type EtcdObservation struct {
	Phase, Name                                string
	Address                                    netip.Addr
	Empty, BootstrapRequested, Leaving, Failed bool
	MemberID, Leader, Term                     uint64
	Members                                    []EtcdMember
}

type EtcdMember struct {
	ID                   uint64
	Name                 string
	PeerURLs, ClientURLs []string
	Learner              bool
}

// Etcd reads the membership controller and, for a voter, the local server.
// A failed read must never look like an empty data directory.
func (c *Client) Etcd(ctx context.Context) (EtcdObservation, error) {
	var o EtcdObservation
	st := c.api.State()
	spec, err := safe.StateGetByID[*etcd.Spec](ctx, st, etcd.SpecID)
	if err != nil || spec.Metadata().Phase() != resource.PhaseRunning {
		return o, readError("etcd spec", err)
	}
	s := spec.TypedSpec()
	if len(s.AdvertisedAddresses) != 1 || !slices.Equal(s.ListenPeerAddresses, s.AdvertisedAddresses) ||
		!slices.Equal(s.ListenClientAddresses, []netip.Addr{netip.MustParseAddr("127.0.0.1"), s.AdvertisedAddresses[0]}) || len(s.ExtraArgs) != 0 {
		return o, errors.New("unexpected etcd listeners or arguments")
	}
	o.Name, o.Address = s.Name, s.AdvertisedAddresses[0]
	membership, err := safe.StateGetByID[*etcd.MembershipStatus](ctx, st, etcd.MembershipStatusID)
	if err != nil || membership.Metadata().Phase() != resource.PhaseRunning {
		return o, readError("etcd membership", err)
	}
	m := membership.TypedSpec()
	o.Phase, o.Failed = m.Phase.String(), m.Error != ""
	if m.MemberID != "" {
		o.MemberID, err = etcd.ParseMemberID(m.MemberID)
		if err != nil || o.MemberID == 0 {
			return o, errors.New("invalid etcd member identity")
		}
	}
	leave, err := safe.StateListAll[*etcd.LeaveRequest](ctx, st)
	if err != nil {
		return o, readError("etcd leave requests", err)
	}
	o.Leaving = leave.Len() > 0
	requests, err := safe.StateListAll[*etcd.BootstrapRequest](ctx, st)
	if err != nil {
		return o, readError("etcd bootstrap requests", err)
	}
	for request := range requests.All() {
		// Talos retains a consumed request with the controller finalizer.
		// Even a consumed request prevents a second bootstrap on this boot.
		if m.Phase != etcd.MembershipPhaseMember || !request.Metadata().Finalizers().Has("etcd.MembershipController") {
			o.BootstrapRequested = true
		}
	}
	if o.Leaving || o.BootstrapRequested {
		return o, nil
	}
	switch m.Phase {
	case etcd.MembershipPhaseJoining:
		// Talos 1.15 reports these initial discovery misses in the error
		// field while all peers are waiting for the first member.
		switch m.Error {
		case "", "no controlplane endpoints discovered yet", "error getting etcd member list: context deadline exceeded":
			o.Failed = false
		}
		if o.MemberID == 0 && !o.Failed {
			o.Empty, err = c.emptyEtcd(ctx, s)
		}
	case etcd.MembershipPhaseMember:
		if o.MemberID != 0 && !o.Failed {
			err = c.etcdVoters(ctx, &o)
		}
	}
	return o, err
}

func (c *Client) emptyEtcd(ctx context.Context, spec *etcd.SpecSpec) (bool, error) {
	st := c.api.State()
	launch, err := safe.StateListAll[*etcd.LaunchSpec](ctx, st)
	if err != nil {
		return false, readError("etcd launch spec", err)
	}
	local, err := safe.StateListAll[*etcd.Member](ctx, st)
	if err != nil {
		return false, readError("local etcd member", err)
	}
	if launch.Len() != 0 || local.Len() != 0 {
		return false, nil
	}
	intent, err := safe.StateGetByID[*etcd.MembershipSpec](ctx, st, etcd.MembershipSpecID)
	if err != nil || intent.Metadata().Phase() != resource.PhaseRunning {
		return false, readError("etcd membership spec", err)
	}
	i := intent.TypedSpec()
	if i.Name != spec.Name || !slices.Equal(i.AdvertisedAddresses, spec.AdvertisedAddresses) {
		return false, errors.New("etcd membership and advertised addresses have not converged")
	}
	if i.ManualInitialCluster || i.InitNode || i.AutoBootstrap {
		return false, errors.New("etcd initialization is already managed")
	}
	mount, err := safe.StateGetByID[*block.VolumeMountStatus](ctx, st, "etcd.MembershipController-"+constants.EtcdDataVolumeID)
	if err != nil || mount.Metadata().Phase() != resource.PhaseRunning || mount.TypedSpec().ReadOnly ||
		mount.TypedSpec().Target != constants.EtcdDataPath || mount.TypedSpec().VolumeID != constants.EtcdDataVolumeID {
		return false, readError("etcd data mount", err)
	}
	// Check the parent for a recovery snapshot or symlink before listing the
	// data directory itself. A complete listing must include its root.
	for _, path := range []string{"/var/lib", constants.EtcdDataPath} {
		stream, err := c.api.LS(ctx, &machine.ListRequest{Root: path})
		if err != nil {
			return false, readError("etcd storage", err)
		}
		var root, dir bool
		for {
			f, err := stream.Recv()
			if err == io.EOF {
				break
			}
			if err != nil || f == nil || f.Error != "" || f.Metadata.GetError() != "" || f.Metadata.GetStatus() != nil {
				return false, readError("etcd directory listing", err)
			}
			if f.RelativeName == "." {
				root = f.IsDir && f.Link == ""
			} else if path == constants.EtcdDataPath || f.RelativeName == "etcd.snapshot" {
				return false, nil
			} else if f.RelativeName == "etcd" {
				dir = f.IsDir && f.Link == ""
			}
		}
		if !root || path == "/var/lib" && !dir {
			return false, errors.New("incomplete etcd directory listing")
		}
	}
	return true, nil
}

func (c *Client) etcdVoters(ctx context.Context, o *EtcdObservation) error {
	svc, err := safe.StateGetByID[*v1alpha1.Service](ctx, c.api.State(), "etcd")
	if err != nil || svc.Metadata().Phase() != resource.PhaseRunning || !svc.TypedSpec().Running ||
		!svc.TypedSpec().Healthy || svc.TypedSpec().Unknown {
		return readError("etcd service health", err)
	}
	status, err := c.api.EtcdStatus(ctx)
	if err != nil || len(status.GetMessages()) != 1 || status.Messages[0].GetMemberStatus() == nil {
		return readError("local etcd status", err)
	}
	s := status.Messages[0].MemberStatus
	if s.MemberId != o.MemberID || s.IsLearner || len(s.Errors) > 0 || s.RaftAppliedIndex == 0 || s.RaftAppliedIndex > s.RaftIndex {
		return errors.New("local etcd voter identity or health is unconfirmed")
	}
	o.Leader, o.Term = s.Leader, s.RaftTerm
	list, err := c.api.EtcdMemberList(ctx, &machine.EtcdMemberListRequest{QueryLocal: true})
	if err != nil || len(list.GetMessages()) != 1 || len(list.Messages[0].GetMembers()) == 0 {
		return readError("local etcd member list", err)
	}
	for _, m := range list.Messages[0].Members {
		if m == nil || m.Id == 0 {
			return errors.New("missing etcd member identity")
		}
		o.Members = append(o.Members, EtcdMember{m.Id, m.Hostname, m.PeerUrls, m.ClientUrls, m.IsLearner})
	}
	return nil
}

// Bootstrap sends one asynchronous initialization request. The caller must
// establish eligibility first and observe membership again after dispatch.
func (c *Client) Bootstrap(ctx context.Context) error {
	err := c.api.Bootstrap(ctx, &machine.BootstrapRequest{})
	switch status.Code(err) {
	case codes.OK:
		return nil
	case codes.PermissionDenied, codes.Unauthenticated:
		return fs.ErrPermission
	case codes.FailedPrecondition, codes.InvalidArgument, codes.AlreadyExists:
		return fs.ErrInvalid
	default:
		return errors.New("unconfirmed Talos bootstrap request")
	}
}

// ForfeitLeadership asks the local leader to transfer leadership to a peer.
func (c *Client) ForfeitLeadership(ctx context.Context) error {
	_, err := c.api.EtcdForfeitLeadership(ctx, &machine.EtcdForfeitLeadershipRequest{})
	return err
}

// LeaveEtcd delegates local member removal and data cleanup to Talos.
func (c *Client) LeaveEtcd(ctx context.Context) error {
	return c.api.EtcdLeaveCluster(ctx, &machine.EtcdLeaveClusterRequest{})
}
