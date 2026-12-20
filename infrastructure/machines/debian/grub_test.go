package debian

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/state/impl/inmem"
	"github.com/cosi-project/runtime/pkg/state/impl/namespaced"
	networkpb "github.com/siderolabs/talos/pkg/machinery/api/resource/definitions/network"
	"github.com/siderolabs/talos/pkg/machinery/cel/celenv"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	talosblock "github.com/siderolabs/talos/pkg/machinery/resources/block"
	"github.com/siderolabs/talos/pkg/machinery/resources/hardware"
	"github.com/siderolabs/talos/pkg/machinery/resources/network"
	"github.com/siderolabs/talos/pkg/machinery/resources/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func grubRequest(t *testing.T) (RAMBootRequest, Facts) {
	t.Helper()
	r := bootRequest()
	h, _ := syntheticKey(t)
	r.Target.HostKey = hostLine(h)
	r.Network = BootNetwork{netip.MustParseAddr("10.68.0.254"), netip.MustParseAddr("10.68.0.2"), netip.MustParseAddrPort("192.0.2.10:51820")}
	v := bootSample(false)
	v["grub"] = strings.Repeat("a", 64)
	f, err := parse(r.Target, envelope(v))
	if err != nil {
		t.Fatal(err)
	}
	return r, f
}

func TestGRUBFirst(t *testing.T) {
	r, f := grubRequest(t)
	approved, err := r.Pin(f)
	if err != nil || !approved.UsesGRUB() || strings.Contains(approved.pins.args, "talos.config.early") {
		t.Fatal("expected GRUB with a network-only image", err)
	}
	f.grub = "none"
	if approved.Preflight(f) == nil {
		t.Fatal("silently switched to kexec after approval")
	}
	fallback, err := r.Pin(f)
	if err != nil || fallback.UsesGRUB() || !strings.Contains(fallback.pins.args, "talos.config.early") {
		t.Fatal("missing kexec fallback", err)
	}
	f.KexecDisabled = true
	if _, err := r.Pin(f); !errors.Is(err, ErrPrerequisite) {
		t.Fatal("neither method available")
	}
	f.grub = strings.Repeat("b", 64)
	if _, err := r.Pin(f); err != nil {
		t.Fatal("GRUB required kexec", err)
	}
	f.KexecDisabled, f.grub = false, "pending"
	if _, err := r.Pin(f); !errors.Is(err, ErrPrerequisite) {
		t.Fatal("fell back with an unresolved GRUB handoff")
	}
}

type metalBoot struct{}

func (metalBoot) String() string        { return "metal" }
func (metalBoot) RequiresInstall() bool { return true }
func (metalBoot) InContainer() bool     { return false }

func TestGRUBNetwork(t *testing.T) {
	for _, static := range []bool{false, true} {
		r, f := grubRequest(t)
		if static {
			f.Link.StaticIPv4 = true
			f.Link.Gateway = "198.51.100.1"
			f.Link.Routes[0].Gateway = f.Link.Gateway
			f.Link.Resolvers = []netip.Addr{netip.MustParseAddr("192.0.2.53")}
		}
		pin, err := r.Pin(f)
		if err != nil {
			t.Fatal(err)
		}
		pin.MachineConfig = []byte("never-in-boot-image")
		data, _, closePeer, err := pin.temporaryNetwork()
		if err != nil {
			t.Fatal(err)
		}
		closePeer()
		defer clear(data)
		config, err := configloader.NewFromBytes(data)
		if err != nil || config.CompleteForBoot() || bytes.Contains(data, pin.MachineConfig) ||
			bytes.Contains(data, []byte("UnattendedInstallConfig")) || !bytes.Contains(data, []byte("ingress: block")) ||
			!bytes.Contains(data, []byte("10.68.0.254/32")) || !bytes.Contains(data, []byte("198.51.100.40/32")) ||
			bytes.Contains(data, []byte("DHCPv4Config")) == static ||
			bytes.Contains(data, []byte("198.51.100.1/32")) != static {
			t.Fatal("invalid temporary network or exposed credentials")
		}
		if _, err = config.ValidateAsClient(metalBoot{}, validation.WithLocal(), validation.WithStrict()); err != nil {
			t.Fatal("Talos rejected the temporary network")
		}
		aliases := config.NetworkLinkAliasConfigs()
		if len(aliases) != 1 || aliases[0].Name() != "uplink0" || bytes.Contains(data, []byte("name: "+f.Link.Name)) {
			t.Fatal("temporary uplink depends on Debian interface naming")
		}
		mac, _ := net.ParseMAC(f.Link.MAC)
		other, _ := net.ParseMAC("02:00:00:ff:ff:ff")
		for _, test := range []struct {
			permanent, active net.HardwareAddr
			want              bool
		}{{mac, mac, true}, {nil, mac, true}, {other, mac, false}, {nil, other, false}} {
			link := &networkpb.LinkStatusSpec{PermanentAddr: test.permanent, HardwareAddr: test.active}
			matched, err := aliases[0].LinkSelector().EvalBool(celenv.LinkLocator(), map[string]any{"link": link})
			if err != nil || matched != test.want {
				t.Fatal("Talos evaluated the MAC selector incorrectly", err)
			}
		}
	}
}

func TestGRUBReadErrors(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.PermissionDenied, codes.Unimplemented} {
		err := bootReadError(runtime.DevicesStatusType, status.Error(code, "private detail"))
		wait := code == codes.Unavailable || code == codes.DeadlineExceeded
		if errors.Is(err, errWaitingBoot) != wait || !strings.Contains(err.Error(), runtime.DevicesStatusType) ||
			!strings.Contains(err.Error(), code.String()) || strings.Contains(err.Error(), "private detail") {
			t.Fatalf("unexpected handling of %s, got %v", code, err)
		}
	}
}

func TestGRUBGuestIdentity(t *testing.T) {
	r, f := grubRequest(t)
	r, err := r.Pin(f)
	if err != nil {
		t.Fatal(err)
	}
	st := namespaced.NewState(inmem.Build)
	ctx := t.Context()
	add := func(v resource.Resource) {
		if err := st.Create(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	status := runtime.NewMachineStatus()
	status.TypedSpec().Stage = runtime.MachineStageMaintenance
	add(status)
	wait := func() {
		t.Helper()
		if _, err := r.maintenance(ctx, st); !errors.Is(err, errWaitingBoot) {
			t.Fatal("expected to wait for device discovery", err)
		}
	}
	wait()
	devices := runtime.NewDevicesStatus(runtime.NamespaceName, runtime.DevicesID)
	add(devices)
	wait()
	devices.TypedSpec().Ready = true
	if err := st.Update(ctx, devices); err != nil {
		t.Fatal(err)
	}
	request := talosblock.NewDiscoveryRefreshRequest(talosblock.NamespaceName, talosblock.RefreshID)
	request.TypedSpec().Request = 2
	add(request)
	wait()
	refresh := talosblock.NewDiscoveryRefreshStatus(talosblock.NamespaceName, talosblock.RefreshID)
	refresh.TypedSpec().Request = 1
	add(refresh)
	wait()
	refresh.TypedSpec().Request = 2
	if err := st.Update(ctx, refresh); err != nil {
		t.Fatal(err)
	}
	id := runtime.NewBootID()
	id.TypedSpec().BootID = uuid
	add(id)
	si := hardware.NewSystemInformation(hardware.SystemInformationID)
	si.TypedSpec().UUID = f.Identity.UUID
	add(si)
	// The same NIC has a different kernel name under Talos.
	const physical = "ens3"
	link := network.NewLinkStatus(network.NamespaceName, physical)
	link.TypedSpec().Type, link.TypedSpec().Alias = nethelpers.LinkEther, "uplink0"
	link.TypedSpec().OperationalState = nethelpers.OperStateUp
	mac, _ := net.ParseMAC(f.Link.MAC)
	link.TypedSpec().HardwareAddr = []byte(mac)
	link.TypedSpec().PermanentAddr = []byte(mac)
	add(link)
	ip := netip.PrefixFrom(netip.MustParseAddr(f.Link.Address), f.Link.PrefixLength)
	addr := network.NewAddressStatus(network.NamespaceName, physical+"/"+ip.String())
	addr.TypedSpec().Address, addr.TypedSpec().LinkName = ip, physical
	add(addr)
	disk := talosblock.NewDisk(talosblock.NamespaceName, filepath.Base(f.Identity.Disk))
	disk.TypedSpec().DevPath, disk.TypedSpec().Size = f.Identity.Disk, uint64(f.Identity.Bytes)
	add(disk)
	for _, p := range f.Partitions {
		v := talosblock.NewDiscoveredVolume(talosblock.NamespaceName, filepath.Base(p.Path))
		v.TypedSpec().ParentDevPath = f.Identity.Disk
		v.TypedSpec().DevPath, v.TypedSpec().PartitionUUID = p.Path, p.UUID
		v.TypedSpec().Size, v.TypedSpec().Offset = uint64(p.Bytes), uint64(p.StartBytes)
		add(v)
	}
	if boot, err := r.maintenance(ctx, st); err != nil || boot != uuid {
		t.Fatal("refused verified boot", err)
	}
	add(talosblock.NewDisk(talosblock.NamespaceName, "vdb"))
	if _, err := r.maintenance(ctx, st); !errors.Is(err, ErrIdentity) {
		t.Fatal("authorized changed storage", err)
	}
}

func TestGRUBHelper(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 unavailable")
	}
	source, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), python, "-I", "-B", "-S", filepath.Join(source, "testdata/grub.py"), source)
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GRUB staging: %v: %s", err, out)
	}
}
