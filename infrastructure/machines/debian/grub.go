package debian

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/cosi-project/runtime/pkg/state"
	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/client"
	talosblock "github.com/siderolabs/talos/pkg/machinery/resources/block"
	"github.com/siderolabs/talos/pkg/machinery/resources/hardware"
	"github.com/siderolabs/talos/pkg/machinery/resources/network"
	"github.com/siderolabs/talos/pkg/machinery/resources/runtime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/networking"
	"github.com/theking90000/chomage/infrastructure/networking/management"
)

// BootNetwork reuses the declared private addresses, never the cluster keys.
// A fresh pair exists only for this invocation and the one GRUB boot.
type BootNetwork struct {
	Operator, Node netip.Addr
	Endpoint       netip.AddrPort
}

func (req RAMBootRequest) temporaryNetwork() ([]byte, *client.Client, func(), error) {
	n := req.pins.network
	link := req.pins.facts.Link
	node := networking.Node{Link: link.Name, MAC: link.MAC, DHCP4: !link.StaticIPv4, Tunnel: n.Node}
	if link.StaticIPv4 {
		node.IPv4 = netip.PrefixFrom(netip.MustParseAddr(link.Address), link.PrefixLength)
		node.Gateway4 = netip.MustParseAddr(link.Gateway)
		node.Resolvers = link.Resolvers
	}
	guest, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, nil, ErrStaging
	}
	local, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, nil, ErrStaging
	}
	key := guest.Bytes()
	defer clear(key)
	data, err := node.BootNetwork(req.AdminIPv4, n.Operator, n.Endpoint.Port(), key, base64.StdEncoding.EncodeToString(local.PublicKey().Bytes()))
	if err != nil {
		return nil, nil, nil, err
	}
	localKey := local.Bytes()
	defer clear(localKey)
	dial, closePeer, err := management.OpenBootPeer(n.Operator, n.Node, n.Endpoint, localKey, guest.PublicKey().Bytes())
	if err != nil {
		clear(data)
		return nil, nil, nil, err
	}
	// Talos generates a self-signed maintenance certificate. Authenticate
	// the peer with the one-use WireGuard key delivered over pinned SSH,
	// then require the same certificate on every reconnect.
	var mu sync.Mutex
	var cert []byte
	cfg := &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		mu.Lock()
		defer mu.Unlock()
		if len(cs.PeerCertificates) == 0 {
			return ErrIdentity
		}
		raw := cs.PeerCertificates[0].Raw
		if cert == nil {
			cert = bytes.Clone(raw)
		}
		if !bytes.Equal(raw, cert) {
			return ErrIdentity
		}
		return nil
	}}
	api, err := client.New(context.Background(), client.WithTLSConfig(cfg), client.WithEndpoints(n.Node.String()),
		client.WithGRPCDialOptions(grpc.WithNoProxy(), grpc.WithDisableRetry(), grpc.WithContextDialer(dial)))
	if err != nil {
		clear(data)
		closePeer()
		return nil, nil, nil, ErrStaging
	}
	return data, api, func() { api.Close(); closePeer() }, nil
}

var errWaitingBoot = errors.New("waiting for Talos maintenance")

func bootReadError(kind string, err error) error {
	code := status.Code(err)
	switch {
	case state.IsNotFoundError(err), code == codes.NotFound:
		return fmt.Errorf("%w, %s not yet present", errWaitingBoot, kind)
	case errors.Is(err, context.DeadlineExceeded), code == codes.DeadlineExceeded, code == codes.Unavailable:
		return fmt.Errorf("%w, reading %s over temporary WireGuard (%s)", errWaitingBoot, kind, code)
	default:
		// Never log the response or retry a denied or unsupported read.
		return fmt.Errorf("cannot read Talos %s during GRUB boot (%s)", kind, code)
	}
}

// Talos 1.14 does not publish DiscoveredVolumesStatus. Check the same
// device readiness and completed discovery refresh through its public API.
func volumeDiscovery(ctx context.Context, st state.CoreStateReader) error {
	devices, err := safe.StateGetByID[*runtime.DevicesStatus](ctx, st, runtime.DevicesID)
	if err != nil {
		return bootReadError(runtime.DevicesStatusType, err)
	}
	if !devices.TypedSpec().Ready {
		return fmt.Errorf("%w, devices are still settling", errWaitingBoot)
	}
	request, err := safe.StateGetByID[*talosblock.DiscoveryRefreshRequest](ctx, st, talosblock.RefreshID)
	if err != nil {
		return bootReadError(talosblock.DiscoveryRefreshRequestType, err)
	}
	completed, err := safe.StateGetByID[*talosblock.DiscoveryRefreshStatus](ctx, st, talosblock.RefreshID)
	if err != nil {
		return bootReadError(talosblock.DiscoveryRefreshStatusType, err)
	}
	want, got := request.TypedSpec().Request, completed.TypedSpec().Request
	if want <= 0 || got != want {
		return fmt.Errorf("%w, disk discovery refresh requested %d, completed %d", errWaitingBoot, want, got)
	}
	return nil
}

// The GRUB image has no install directive. Recheck the new boot, identity
// and disk before delivering the only payload that can start installation.
func (req RAMBootRequest) maintenance(ctx context.Context, st state.CoreStateReader) (string, error) {
	status, err := safe.StateGetByID[*runtime.MachineStatus](ctx, st, runtime.MachineStatusID)
	if err != nil {
		return "", bootReadError(runtime.MachineStatusType, err)
	}
	if status.TypedSpec().Stage == runtime.MachineStageBooting {
		return "", fmt.Errorf("%w, machine is booting", errWaitingBoot)
	}
	if status.TypedSpec().Stage != runtime.MachineStageMaintenance {
		return "", fmt.Errorf("%w, expected Talos maintenance mode", ErrIdentity)
	}
	if err := volumeDiscovery(ctx, st); err != nil {
		return "", err
	}
	id, err := safe.StateGetByID[*runtime.BootID](ctx, st, runtime.BootIDID)
	if err != nil || !coreapi.UUID(id.TypedSpec().BootID) || id.TypedSpec().BootID == req.ExpectedBootID {
		return "", fmt.Errorf("%w, new Talos boot", ErrIdentity)
	}
	want := req.Target.Identity
	info, err := safe.StateGetByID[*hardware.SystemInformation](ctx, st, hardware.SystemInformationID)
	if err != nil || !strings.EqualFold(info.TypedSpec().UUID, want.UUID) {
		return "", fmt.Errorf("%w, GRUB guest UUID", ErrIdentity)
	}
	links, err := safe.StateListAll[*network.LinkStatus](ctx, st)
	if err != nil {
		return "", bootReadError(network.LinkStatusType, err)
	}
	ifaces := make(map[string]networking.LinkStatus, links.Len())
	for link := range links.All() {
		l := link.TypedSpec()
		ifaces[link.Metadata().ID()] = networking.LinkStatus{
			Alias: l.Alias, Type: l.Type.String(), Kind: l.Kind, OperationalState: l.OperationalState.String(),
			HardwareAddr: l.HardwareAddr.String(), PermanentAddr: l.PermanentAddr.String(),
		}
	}
	physical, err := networking.PhysicalUplink(ifaces, want.MAC, networking.UplinkAlias)
	if err != nil {
		return "", fmt.Errorf("%w, GRUB guest interface", ErrIdentity)
	}
	f := req.pins.facts
	ip := netip.PrefixFrom(netip.MustParseAddr(req.Target.Address), f.Link.PrefixLength)
	address, err := safe.StateGetByID[*network.AddressStatus](ctx, st, physical+"/"+ip.String())
	if err != nil || address.TypedSpec().Address != ip || address.TypedSpec().LinkName != physical {
		return "", fmt.Errorf("%w, GRUB guest management address", ErrIdentity)
	}
	system, err := safe.StateListAll[*talosblock.SystemDisk](ctx, st)
	if err != nil || system.Len() != 0 {
		return "", fmt.Errorf("%w, cannot exclude an installed system disk", ErrIdentity)
	}
	disks, err := safe.StateListAll[*talosblock.Disk](ctx, st)
	if err != nil {
		return "", ErrIncomplete
	}
	found := false
	for disk := range disks.All() {
		d := disk.TypedSpec()
		if d.DevPath == want.Disk {
			if found || d.Size != uint64(want.Bytes) || d.Readonly || d.CDROM || len(d.SecondaryDisks) != 0 {
				return "", fmt.Errorf("%w, GRUB installation disk", ErrIdentity)
			}
			found = true
		} else if !d.Readonly && !d.CDROM {
			return "", fmt.Errorf("%w, unexpected writable disk", ErrIdentity)
		}
	}
	if !found {
		return "", fmt.Errorf("%w, missing GRUB installation disk", ErrIdentity)
	}
	layout, err := safe.StateListAll[*talosblock.DiscoveredVolume](ctx, st)
	if err != nil {
		return "", ErrIncomplete
	}
	expected := make(map[string]Partition, len(f.Partitions))
	for _, p := range f.Partitions {
		expected[p.Path] = p
	}
	for part := range layout.All() {
		v := part.TypedSpec()
		if v.ParentDevPath != want.Disk {
			continue
		}
		p, ok := expected[v.DevPath]
		if !ok || v.Size != uint64(p.Bytes) || v.Offset != uint64(p.StartBytes) ||
			(f.PartitionTable == "gpt" && !strings.EqualFold(v.PartitionUUID, p.UUID)) {
			return "", fmt.Errorf("%w, Debian partition changed", ErrIdentity)
		}
		delete(expected, v.DevPath)
	}
	if len(expected) != 0 {
		return "", fmt.Errorf("%w, missing Debian partition", ErrIdentity)
	}
	return id.TypedSpec().BootID, nil
}

func (req RAMBootRequest) configureGRUB(ctx context.Context, api *client.Client) error {
	if req.Step != nil {
		req.Step("Waiting for the GRUB boot on the temporary WireGuard connection")
	}
	var last string
	var reported time.Time
	for {
		check, cancel := context.WithTimeout(ctx, 15*time.Second)
		boot, err := req.maintenance(check, api.COSI)
		cancel()
		if errors.Is(err, errWaitingBoot) {
			if req.Step != nil && (last != err.Error() || time.Since(reported) >= 30*time.Second) {
				last, reported = err.Error(), time.Now()
				req.Step(last + " (retry in 5s)")
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("%w, GRUB boot unconfirmed, %v", ctx.Err(), err)
			case <-time.After(5 * time.Second):
				continue
			}
		}
		if err != nil {
			return err
		}
		v, err := api.Version(ctx)
		if err != nil || len(v.GetMessages()) != 1 || v.Messages[0].GetVersion().GetTag() != req.Version ||
			v.Messages[0].GetVersion().GetArch() != req.Target.Arch || v.Messages[0].GetVersion().GetOs() != "linux" ||
			v.Messages[0].GetPlatform().GetName() != "metal" || v.Messages[0].GetPlatform().GetMode() != "metal" {
			return fmt.Errorf("%w, GRUB Talos release or platform", ErrIdentity)
		}
		if err := req.VerifyInstall(ctx); err != nil {
			return err
		}
		again, err := req.maintenance(ctx, api.COSI)
		if err != nil {
			return err
		}
		if again != boot {
			return fmt.Errorf("%w, GRUB boot changed before installation", ErrIdentity)
		}
		if req.Step != nil {
			req.Step("Verified Talos RAM boot and disk, sending the installation configuration once")
		}
		// Applying the full configuration replaces this peer, so a lost
		// response is expected. Only the installed API can prove success.
		send, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_, err = api.ApplyConfiguration(send, &machine.ApplyConfigurationRequest{Mode: machine.ApplyConfigurationRequest_AUTO, Data: req.MachineConfig})
		switch status.Code(err) {
		case codes.OK:
			return nil
		case codes.InvalidArgument, codes.PermissionDenied, codes.Unauthenticated, codes.FailedPrecondition:
			return errors.New("Talos rejected the installation configuration, inspect the maintenance console")
		default:
			return ErrHandoffUnconfirmed
		}
	}
}
