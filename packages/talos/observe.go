package talos

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	"github.com/siderolabs/talos/pkg/machinery/resources/block"
	mc "github.com/siderolabs/talos/pkg/machinery/resources/config"
	"github.com/siderolabs/talos/pkg/machinery/resources/hardware"
	"github.com/siderolabs/talos/pkg/machinery/resources/network"
	"github.com/siderolabs/talos/pkg/machinery/resources/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Observation contains evidence from a single boot. Clear Active and
// Persistent after use. Both may contain private keys.
type Observation struct {
	BootID, UUID, Release, Arch, Stage string
	MachineType, Hostname, FQDN        string
	Metal, RBAC                        bool
	InstallPhase, Image, SystemDisk    string
	Disks                              []Disk
	Partitions                         []Partition
	Volumes                            map[string]Volume
	Links                              map[string]Link
	Addresses                          []Address
	Routes                             []Route
	Active, Persistent                 []byte
	ActiveVersion                      string
	Resolvers                          []netip.Addr
}

type Disk struct {
	Path              string
	Size              uint64
	Writable, Layered bool
}

type Partition struct {
	Path, Parent, UUID, Label string
	Offset, Size              uint64
}

type Volume struct {
	Path, Parent     string
	Ready, Partition bool
}

type Link struct {
	Index, MTU                     uint32
	Physical, Up                   bool
	Kind, MAC, PermanentMAC, Alias string
	Type, State, Flags             string
	PublicKey                      string
	ListenPort, FirewallMark       int
	Peers                          []Peer
}

type Peer struct {
	PublicKey, Endpoint string
	AllowedIPs          []netip.Prefix
	Keepalive           time.Duration
	Preshared           bool
}

type Address struct {
	Link         string
	Index        uint32
	Prefix       netip.Prefix
	Local        netip.Addr
	Method       string
	Scope, Flags string
}

type Route struct {
	Link                         string
	Index                        uint32
	Destination                  netip.Prefix
	Source, Gateway              netip.Addr
	Table, Scope, Type, Protocol string
	Priority                     uint32
	Flags                        uint32
	NextHops                     []NextHop
}

type NextHop struct {
	Link    string
	Gateway netip.Addr
}

// The gRPC response may contain configuration values. Report only the
// operation and whether the caller lacks permission.
func readError(operation string, err error) error {
	switch status.Code(err) {
	case codes.PermissionDenied, codes.Unauthenticated:
		return fmt.Errorf("read Talos %s: %w", operation, fs.ErrPermission)
	}
	return fmt.Errorf("cannot verify Talos %s", operation)
}

func (c *Client) bootID(ctx context.Context) (string, error) {
	b, err := safe.StateGetByID[*runtime.BootID](ctx, c.api.COSI, runtime.BootIDID)
	if err != nil || b.Metadata().Phase() != resource.PhaseRunning || b.TypedSpec().BootID == "" {
		return "", readError("boot ID", err)
	}
	return b.TypedSpec().BootID, nil
}

// Observe reads installed or maintenance state without waiting for a change
// of stage. A boot change invalidates every observation, including the YAML.
func (c *Client) Observe(ctx context.Context) (*Observation, error) {
	id, err := c.bootID(ctx)
	if err != nil {
		return nil, err
	}
	o := &Observation{BootID: id}
	if err = c.observe(ctx, o); err == nil {
		var after string
		after, err = c.bootID(ctx)
		if err == nil && id != after {
			err = errors.New("Talos boot changed during observation")
		}
	}
	if err != nil || ctx.Err() != nil {
		clear(o.Active)
		clear(o.Persistent)
		return nil, errors.Join(err, ctx.Err())
	}
	return o, nil
}

var uuid = regexp.MustCompile("^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")

// ValidUUID rejects malformed and placeholder Talos hardware or boot IDs.
func ValidUUID(s string) bool {
	return uuid.MatchString(strings.ToLower(s)) && s != "00000000-0000-0000-0000-000000000000" && !strings.EqualFold(s, "ffffffff-ffff-ffff-ffff-ffffffffffff")
}

func (c *Client) hardwareUUID(ctx context.Context) (string, error) {
	info, err := safe.StateGetByID[*hardware.SystemInformation](ctx, c.api.COSI, hardware.SystemInformationID)
	if err != nil || info.Metadata().Phase() != resource.PhaseRunning {
		return "", readError("hardware UUID", err)
	}
	return info.TypedSpec().UUID, nil
}

func (c *Client) observe(ctx context.Context, o *Observation) error {
	st := c.api.COSI
	reply, err := c.api.Version(ctx)
	if err != nil || len(reply.GetMessages()) != 1 || reply.Messages[0] == nil || reply.Messages[0].GetMetadata().GetError() != "" ||
		reply.Messages[0].GetMetadata().GetStatus() != nil {
		return readError("version", err)
	}
	m := reply.Messages[0]
	o.Release, o.Arch = m.GetVersion().GetTag(), m.GetVersion().GetArch()
	o.Metal = m.GetVersion().GetOs() == "linux" && m.GetPlatform().GetName() == "metal" && m.GetPlatform().GetMode() == "metal"
	o.RBAC = m.GetFeatures().GetRbac()
	o.UUID, err = c.hardwareUUID(ctx)
	if err != nil {
		return err
	}
	stage, err := safe.StateGetByID[*runtime.MachineStatus](ctx, st, runtime.MachineStatusID)
	if err != nil || stage.Metadata().Phase() != resource.PhaseRunning {
		return readError("machine status", err)
	}
	o.Stage = stage.TypedSpec().Stage.String()
	switch stage.TypedSpec().Stage {
	case runtime.MachineStageMaintenance:
		if err := c.maintenanceStorage(ctx, o); err != nil {
			return err
		}
	case runtime.MachineStageRunning:
		if err := c.installedStorage(ctx, o); err != nil {
			return err
		}
		if err := c.configurations(ctx, o); err != nil {
			return err
		}
	default:
		return nil
	}
	disks, err := safe.StateListAll[*block.Disk](ctx, st)
	if err != nil {
		return readError("disks", err)
	}
	for item := range disks.All() {
		d := item.TypedSpec()
		if item.Metadata().Phase() != resource.PhaseRunning || d.DevPath != "/dev/"+item.Metadata().ID() {
			return readError("disk inventory", nil)
		}
		o.Disks = append(o.Disks, Disk{d.DevPath, d.Size, !d.Readonly && !d.CDROM, len(d.SecondaryDisks) > 0})
	}
	return c.links(ctx, o)
}

func (c *Client) installedStorage(ctx context.Context, o *Observation) error {
	st := c.api.COSI
	install, err := safe.StateGetByID[*runtime.UnattendedInstallStatus](ctx, st, runtime.UnattendedInstallStatusID)
	if err != nil || install.Metadata().Phase() != resource.PhaseRunning || install.TypedSpec().Error != "" {
		return readError("installation status", err)
	}
	o.InstallPhase, o.Image = install.TypedSpec().Phase.String(), install.TypedSpec().Image
	disk, err := safe.StateGetByID[*block.SystemDisk](ctx, st, block.SystemDiskID)
	if err != nil || disk.Metadata().Phase() != resource.PhaseRunning || disk.TypedSpec().DevPath != "/dev/"+disk.TypedSpec().DiskID {
		return readError("system disk", err)
	}
	o.SystemDisk = disk.TypedSpec().DevPath
	volumes, err := safe.StateListAll[*block.VolumeStatus](ctx, st)
	if err != nil {
		return readError("volumes", err)
	}
	o.Volumes = map[string]Volume{}
	for item := range volumes.All() {
		v := item.TypedSpec()
		ready := item.Metadata().Phase() == resource.PhaseRunning && v.Phase == block.VolumePhaseReady && v.ErrorMessage == ""
		o.Volumes[item.Metadata().ID()] = Volume{v.Location, v.ParentLocation, ready, v.Type == block.VolumeTypePartition}
	}
	return nil
}

// An empty system disk list is meaningful only after discovery finished.
func (c *Client) maintenanceStorage(ctx context.Context, o *Observation) error {
	st := c.api.COSI
	ready, err := safe.StateGetByID[*runtime.DevicesStatus](ctx, st, runtime.DevicesID)
	if err != nil || ready.Metadata().Phase() != resource.PhaseRunning || !ready.TypedSpec().Ready {
		return readError("device readiness", err)
	}
	req, err := safe.StateGetByID[*block.DiscoveryRefreshRequest](ctx, st, block.RefreshID)
	if err != nil || req.Metadata().Phase() != resource.PhaseRunning || req.TypedSpec().Request <= 0 {
		return readError("disk scan request", err)
	}
	done, err := safe.StateGetByID[*block.DiscoveryRefreshStatus](ctx, st, block.RefreshID)
	if err != nil || done.Metadata().Phase() != resource.PhaseRunning || done.TypedSpec().Request != req.TypedSpec().Request {
		return readError("disk scan completion", err)
	}
	system, err := safe.StateListAll[*block.SystemDisk](ctx, st)
	if err != nil || system.Len() != 0 {
		return readError("absence of an installed system disk", err)
	}
	volumes, err := safe.StateListAll[*block.DiscoveredVolume](ctx, st)
	if err != nil {
		return readError("partition layout", err)
	}
	for item := range volumes.All() {
		if item.Metadata().Phase() != resource.PhaseRunning {
			return readError("partition discovery", nil)
		}
		v := item.TypedSpec()
		o.Partitions = append(o.Partitions, Partition{v.DevPath, v.ParentDevPath, v.PartitionUUID, v.PartitionLabel, v.Offset, v.Size})
	}
	latest, err := safe.StateGetByID[*block.DiscoveryRefreshRequest](ctx, st, block.RefreshID)
	if err != nil || latest.TypedSpec().Request != req.TypedSpec().Request {
		return readError("stable disk scan", err)
	}
	return nil
}

func (c *Client) configurations(ctx context.Context, o *Observation) error {
	role, err := safe.StateGetByID[*mc.MachineType](ctx, c.api.COSI, mc.MachineTypeID)
	if err != nil || role.Metadata().Phase() != resource.PhaseRunning {
		return readError("machine type", err)
	}
	o.MachineType = role.MachineType().String()
	host, err := safe.StateGetByID[*network.HostnameStatus](ctx, c.api.COSI, network.HostnameID)
	if err != nil || host.Metadata().Phase() != resource.PhaseRunning {
		return readError("hostname", err)
	}
	o.Hostname, o.FQDN = host.TypedSpec().Hostname, host.TypedSpec().FQDN()
	configs, err := safe.StateListAll[*mc.MachineConfig](ctx, c.api.COSI)
	if err != nil {
		return readError("machine configurations", err)
	}
	for cfg := range configs.All() {
		if cfg.Metadata().Phase() != resource.PhaseRunning {
			return readError("stable configuration records", nil)
		}
		var dst *[]byte
		switch cfg.Metadata().ID() {
		case mc.ActiveID:
			dst = &o.Active
			o.ActiveVersion = cfg.Metadata().Version().String()
		case mc.PersistentID:
			dst = &o.Persistent
		default:
			return errors.New("unexpected Talos configuration record")
		}
		*dst, err = cfg.Container().EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
		if err != nil || len(*dst) == 0 {
			return readError("machine configuration", err)
		}
	}
	if len(o.Active) == 0 {
		return readError("active configuration", nil)
	}
	return nil
}

// Talos keeps the configured alias (e.g. uplink0) in AddressSpec but
// reports the kernel interface name in AddressStatus.
func (o *Observation) matchAddressSpec(spec *network.AddressSpecSpec) {
	for i := range o.Addresses {
		a := &o.Addresses[i]
		if a.Prefix != spec.Address || spec.LinkName == "" {
			continue
		}
		if a.Link != spec.LinkName {
			link, ok := o.Links[a.Link]
			if !ok || link.Index != a.Index || link.Alias != spec.LinkName {
				continue
			}
		}
		switch spec.ConfigLayer {
		case network.ConfigOperator:
			a.Method = "dhcp"
		case network.ConfigMachineConfiguration:
			a.Method = "static"
		}
	}
}

func (c *Client) links(ctx context.Context, o *Observation) error {
	links, err := safe.StateListAll[*network.LinkStatus](ctx, c.api.COSI)
	if err != nil {
		return readError("links", err)
	}
	o.Links = map[string]Link{}
	for item := range links.All() {
		if item.Metadata().Phase() != resource.PhaseRunning {
			return readError("stable links", nil)
		}
		l := item.TypedSpec()
		wg := l.Wireguard
		link := Link{Index: l.Index, MTU: l.MTU, Physical: l.Physical(), Up: l.Flags&nethelpers.LinkFlags(nethelpers.LinkUp) != 0,
			Type: l.Type.String(), State: l.OperationalState.String(), Flags: l.Flags.String(),
			Kind: l.Kind, MAC: l.HardwareAddr.String(), PermanentMAC: l.PermanentAddr.String(), Alias: l.Alias,
			PublicKey: wg.PublicKey, ListenPort: wg.ListenPort, FirewallMark: wg.FirewallMark}
		for _, p := range wg.Peers {
			link.Peers = append(link.Peers, Peer{p.PublicKey, p.Endpoint, p.AllowedIPs, p.PersistentKeepaliveInterval, p.PresharedKeyConfigured || p.PresharedKey != ""})
		}
		o.Links[item.Metadata().ID()] = link
	}
	addresses, err := safe.StateListAll[*network.AddressStatus](ctx, c.api.COSI)
	if err != nil {
		return readError("addresses", err)
	}
	for item := range addresses.All() {
		a := item.TypedSpec()
		if item.Metadata().Phase() != resource.PhaseRunning {
			return readError("stable addresses", nil)
		}
		o.Addresses = append(o.Addresses, Address{Link: a.LinkName, Index: a.LinkIndex, Prefix: a.Address, Local: a.Local, Scope: a.Scope.String(), Flags: a.Flags.String()})
	}
	if o.Stage == "maintenance" {
		specs, err := safe.StateListAll[*network.AddressSpec](ctx, c.api.COSI)
		if err != nil {
			return readError("address configuration", err)
		}
		for item := range specs.All() {
			o.matchAddressSpec(item.TypedSpec())
		}
		dns, err := safe.StateGetByID[*network.ResolverSpec](ctx, c.api.COSI, network.ResolverID)
		if err != nil {
			return readError("resolvers", err)
		}
		for _, ns := range dns.TypedSpec().NameServers {
			o.Resolvers = append(o.Resolvers, ns.Addr)
		}
	}
	routes, err := safe.StateListAll[*network.RouteStatus](ctx, c.api.COSI)
	if err != nil {
		return readError("routes", err)
	}
	for item := range routes.All() {
		r := item.TypedSpec()
		if item.Metadata().Phase() != resource.PhaseRunning {
			return readError("stable routes", nil)
		}
		route := Route{Link: r.OutLinkName, Index: r.OutLinkIndex, Destination: r.Destination, Source: r.Source, Gateway: r.Gateway,
			Table: r.Table.String(), Scope: r.Scope.String(), Type: r.Type.String(), Protocol: r.Protocol.String(), Priority: r.Priority, Flags: uint32(r.Flags)}
		for _, hop := range r.NextHops {
			route.NextHops = append(route.NextHops, NextHop{hop.OutLinkName, hop.Gateway})
		}
		o.Routes = append(o.Routes, route)
	}
	return nil
}
