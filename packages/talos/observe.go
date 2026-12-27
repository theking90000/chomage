package talos

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"regexp"
	"strings"

	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/siderolabs/talos/pkg/machinery/resources/block"
	"github.com/siderolabs/talos/pkg/machinery/resources/hardware"
	netres "github.com/siderolabs/talos/pkg/machinery/resources/network"
	"github.com/siderolabs/talos/pkg/machinery/resources/runtime"
)

var (
	errEvidence = errors.New("insufficient evidence for this boot")
	errConflict = errors.New("target differs from the authorized machine")
	errBusy     = errors.New("waiting for Talos to finish booting or installing")
	bootPattern = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
)

type partition struct {
	offset, size uint64
	uuid         string
}

// Facts to compare across the change of operating system. Never reconstruct
// these from the new host's claims or from the local status cache.
type host struct {
	uuid, mac, arch, disk, provisionalBoot string
	size                                   uint64
	partitions                             map[string]partition
	dhcp                                   bool
	address                                netip.Prefix
	gateway                                netip.Addr
	dns                                    []netip.Addr
}

func (s session) bootID(ctx context.Context) (string, error) {
	id, err := safe.StateGetByID[*runtime.BootID](ctx, s.COSI, runtime.BootIDID)
	if err != nil || !bootPattern.MatchString(id.TypedSpec().BootID) {
		return "", errEvidence
	}
	return id.TypedSpec().BootID, nil
}

// A successful Version RPC proves neither the physical identity nor an
// installed boot. Check the same hardware in maintenance and after reboot.
func (s session) inspect(ctx context.Context, h host, maintenance bool) (string, error) {
	boot, err := s.bootID(ctx)
	if err != nil {
		return "", err
	}
	v, err := s.Version(ctx)
	if err != nil || len(v.GetMessages()) != 1 {
		return "", errEvidence
	}
	m := v.Messages[0]
	if installer[h.arch] == "" || m.GetVersion().GetTag() != release || m.GetVersion().GetArch() != h.arch ||
		m.GetVersion().GetOs() != "linux" || m.GetPlatform().GetName() != "metal" ||
		m.GetPlatform().GetMode() != "metal" || boot == h.provisionalBoot ||
		!maintenance && !m.GetFeatures().GetRbac() {
		return "", errConflict
	}
	info, err := safe.StateGetByID[*hardware.SystemInformation](ctx, s.COSI, hardware.SystemInformationID)
	if err != nil {
		return "", errEvidence
	}
	if h.uuid == "" || h.mac == "" || h.size == 0 || !strings.EqualFold(info.TypedSpec().UUID, h.uuid) {
		return "", errConflict
	}
	links, err := safe.StateListAll[*netres.LinkStatus](ctx, s.COSI)
	if err != nil {
		return "", errEvidence
	}
	var uplink string
	for link := range links.All() {
		l := link.TypedSpec()
		if !l.Physical() || l.HardwareAddr.String() != h.mac {
			continue
		}
		if uplink != "" || len(l.PermanentAddr) > 0 && l.PermanentAddr.String() != h.mac {
			return "", errConflict
		}
		uplink = link.Metadata().ID()
	}
	if uplink == "" {
		return "", errConflict
	}
	addr, err := safe.StateGetByID[*netres.AddressStatus](ctx, s.COSI, uplink+"/"+h.address.String())
	if err != nil || addr.TypedSpec().Address != h.address || addr.TypedSpec().LinkName != uplink {
		return "", errEvidence
	}

	status, err := safe.StateGetByID[*runtime.MachineStatus](ctx, s.COSI, runtime.MachineStatusID)
	if err != nil {
		return "", errEvidence
	}
	switch status.TypedSpec().Stage {
	case runtime.MachineStageBooting, runtime.MachineStageInstalling, runtime.MachineStageRebooting:
		return "", errBusy
	case runtime.MachineStageMaintenance:
		if !maintenance {
			return "", errConflict
		}
		if err := s.beforeInstall(ctx, h); err != nil {
			return "", err
		}
	case runtime.MachineStageRunning:
		if maintenance {
			return "", errConflict
		}
		if err := s.afterInstall(ctx, h); err != nil {
			return "", err
		}
	default:
		return "", errEvidence
	}
	disks, err := safe.StateListAll[*block.Disk](ctx, s.COSI)
	if err != nil {
		return "", errEvidence
	}
	found := false
	for disk := range disks.All() {
		d := disk.TypedSpec()
		if d.DevPath != h.disk {
			if maintenance && !d.Readonly && !d.CDROM {
				return "", errConflict
			}
			continue
		}
		if found || d.Size != h.size || d.Readonly || d.CDROM || len(d.SecondaryDisks) > 0 {
			return "", errConflict
		}
		found = true
	}
	again, err := s.bootID(ctx)
	if !found || err != nil || again != boot {
		return "", errEvidence
	}
	return boot, nil
}

// An empty SystemDisk list means nothing until Talos has discovered disks.
func (s session) beforeInstall(ctx context.Context, h host) error {
	devices, err := safe.StateGetByID[*runtime.DevicesStatus](ctx, s.COSI, runtime.DevicesID)
	if err != nil || !devices.TypedSpec().Ready {
		return errEvidence
	}
	request, err := safe.StateGetByID[*block.DiscoveryRefreshRequest](ctx, s.COSI, block.RefreshID)
	if err != nil || request.TypedSpec().Request <= 0 {
		return errEvidence
	}
	done, err := safe.StateGetByID[*block.DiscoveryRefreshStatus](ctx, s.COSI, block.RefreshID)
	if err != nil || done.TypedSpec().Request != request.TypedSpec().Request {
		return errEvidence
	}
	system, err := safe.StateListAll[*block.SystemDisk](ctx, s.COSI)
	if err != nil {
		return errEvidence
	}
	if system.Len() != 0 || len(h.partitions) == 0 {
		return errConflict
	}
	volumes, err := safe.StateListAll[*block.DiscoveredVolume](ctx, s.COSI)
	if err != nil {
		return errEvidence
	}
	left := maps.Clone(h.partitions)
	for volume := range volumes.All() {
		v := volume.TypedSpec()
		if v.ParentDevPath != h.disk {
			continue
		}
		p, ok := left[v.DevPath]
		if !ok || p.offset != v.Offset || p.size != v.Size || p.uuid != "" && !strings.EqualFold(p.uuid, v.PartitionUUID) ||
			v.PartitionLabel == "STATE" {
			return errConflict
		}
		delete(left, v.DevPath)
	}
	if len(left) != 0 {
		return errConflict
	}
	return nil
}

func (s session) afterInstall(ctx context.Context, h host) error {
	status, err := safe.StateGetByID[*runtime.UnattendedInstallStatus](ctx, s.COSI, runtime.UnattendedInstallStatusID)
	if err != nil {
		return errEvidence
	}
	st := status.TypedSpec()
	if st.Image != installer[h.arch] || st.Error != "" {
		return errConflict
	}
	switch st.Phase {
	case runtime.UnattendedInstallPhasePending, runtime.UnattendedInstallPhaseInstalling, runtime.UnattendedInstallPhaseWaitingForReboot:
		return errBusy
	case runtime.UnattendedInstallPhaseInstalled:
	default:
		return errConflict
	}
	disk, err := safe.StateGetByID[*block.SystemDisk](ctx, s.COSI, block.SystemDiskID)
	if err != nil {
		return errEvidence
	}
	if disk.TypedSpec().DevPath != h.disk {
		return errConflict
	}
	return nil
}
