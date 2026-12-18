package maintenance

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
)

const (
	address = "192.0.2.10"
	admin   = "198.51.100.40/32"
	uuid    = "e637fcec-94c6-40da-8eac-a2d819180051"
	bootID  = "d5c695bc-21d7-4321-98ca-494630a44f59"
	private = "UNPRINTABLE"
	ack     = "Applied configuration without a reboot\n"
)

func syntheticHostKey(t *testing.T, seed byte) string {
	t.Helper()
	host, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32)).Public())
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(host)), "\n")
}

func syntheticPin(label string) string {
	sum := sha256.Sum256([]byte("disposable console fingerprint " + label))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func request(t *testing.T) (intent.Config, string) {
	t.Helper()
	c := intent.Config{
		Cluster: intent.Cluster{Name: "workshop", Talos: artifacts.Version, Kubernetes: "v1.37.1", Flux: "v2.10.2",
			Trust: intent.Trust{TalosCA: "sha256:" + strings.Repeat("a", 64), KubernetesCA: "sha256:" + strings.Repeat("b", 64), Pending: intent.Installing}},
		GitOps: &intent.GitOps{Repository: "ssh://git@git.example.org/group/demo.git", Branch: "main", SyncNamespace: "sync", WorkloadNamespace: "workloads"},
		Machines: map[string]intent.Machine{"beacon": {
			Role: "controlplane", Hostname: "beacon", Address: address, Arch: "amd64", Firmware: "bios",
			Identity:     intent.Identity{UUID: uuid, MAC: "02:00:00:00:00:10", Disk: "/dev/vda", Bytes: 42949672960},
			Provisioning: &intent.Provisioning{User: "debian", HostKey: syntheticHostKey(t, 7), Link: "ens3", AdminIPv4: admin},
		}},
	}
	return c, syntheticPin("beacon")
}

// Synthetic talosctl get -o json fixtures. Each resource is an independent
// object. In a successful empty list talosctl emits no bytes.
func record(kind, id, spec string) string {
	ns := "runtime"
	switch kind {
	case links, addresses, routes, chains:
		ns = "network"
	case systemInfo:
		ns = "hardware"
	}
	return fmt.Sprintf(`{"node":"192.0.2.10","metadata":{"id":%q,"namespace":%q,"type":%q,"phase":"running"},"spec":%s}`+"\n", id, ns, kind, spec)
}

const ingressFixture = `{
"type":"filter","hook":"input","priority":"NfTablesChainPriority(-140)","policy":"drop",
"rules":[
 {"matchIIfName":{"interfaceName":["lo","siderolink","siderolinktun","kubespan"],"operator":"=="},"anonymousCounter":true,"verdict":"accept"},
 {"matchConntrackState":{"states":["established","related"]},"anonymousCounter":true,"verdict":"accept"},
 {"matchConntrackState":{"states":["invalid"]},"anonymousCounter":true,"verdict":"drop"},
 {"matchLayer4":{"protocol":"icmp","matchICMPType":{"types":[13,14,17,18]}},"anonymousCounter":true,"verdict":"drop"},
 {"matchLayer4":{"protocol":"icmp"},"matchLimit":{"packetRatePerSecond":5},"anonymousCounter":true,"verdict":"accept"},
 {"matchLayer4":{"protocol":"icmpv6"},"matchLimit":{"packetRatePerSecond":5},"anonymousCounter":true,"verdict":"accept"},
 {"matchSourceAddress":{"includeSubnets":["198.51.100.40/32"]},"matchLayer4":{"protocol":"tcp","matchDestinationPort":{"ranges":[{"lo":50000,"hi":50000}]}},"anonymousCounter":true,"verdict":"accept"}
]}`

func samples() map[string]string {
	return map[string]string{
		"version":  `{"version":{"os":"linux","tag":"v1.14.8","arch":"amd64"},"platform":{"name":"metal","mode":"metal"}}`,
		status:     record(status, "machine", `{"stage":"maintenance","status":{"ready":true,"unmetConditions":[]}}`),
		bootIDs:    record(bootIDs, "boot-id", `{"bootID":"d5c695bc-21d7-4321-98ca-494630a44f59"}`),
		systemInfo: record(systemInfo, "systeminformation", `{"uuid":"E637FCEC-94C6-40DA-8EAC-A2D819180051"}`),
		service:    record(service, "maintenance", `{"listenAddress":":50000","reachableAddresses":["192.0.2.10"]}`),
		links:      record(links, "lo", `{"index":1,"type":"loopback"}`) + record(links, "ens3", `{"hardwareAddr":"02:00:00:00:00:10","index":2,"type":"ether","mtu":1500,"kind":"","operationalState":"up","flags":"UP,BROADCAST,RUNNING,MULTICAST,LOWER_UP"}`),
		addresses:  record(addresses, "lo/127.0.0.1/8", `{"address":"127.0.0.1/8","scope":"host"}`) + record(addresses, "ens3/192.0.2.10/32", `{"address":"192.0.2.10/32","linkName":"ens3","linkIndex":2,"scope":"global","flags":"permanent","family":"inet4"}`),
		routes:     record(routes, "default", `{"family":"inet4","dst":"","gateway":"192.0.2.1","outLinkName":"ens3","outLinkIndex":2,"table":"main","scope":"global","type":"unicast","protocol":"dhcp"}`),
		chains:     record(chains, "ingress", ingressFixture) + record(chains, "prerouting", `{"hook":"prerouting"}`),
		ready:      record(ready, "discovered-volumes-status", `{"ready":true}`),
		disks:      record(disks, "vda", `{"dev_path":"/dev/vda","size":42949672960,"readonly":false,"cdrom":false}`) + record(disks, "sr0", `{"dev_path":"/dev/sr0","size":0,"readonly":true,"cdrom":true}`),
		volumes: record(volumes, "vda", `{"dev_path":"/dev/vda","name":"gpt","type":"disk","size":42949672960,"offset":0}`) +
			record(volumes, "vda1", `{"dev_path":"/dev/vda1","name":"ext4","type":"partition","parent":"vda","parent_dev_path":"/dev/vda","size":40000000000,"offset":1048576,"partition_uuid":"cfed32c6-0580-427c-8e97-2f96d821fa74","partition_type":"0fc63daf-8483-4772-8e79-3d69d8477de4","partition_index":1}`),
		systemDisks: "",
	}
}

type scripted struct {
	t        *testing.T
	pin      string
	host     string
	payload  []byte
	output   map[string]string
	read     map[string]int
	writes   int
	verified int
	override func(string, int, string) (string, string, error)
}

func fixture(t *testing.T, pin string) *scripted {
	return &scripted{t: t, pin: pin, host: address, payload: []byte(private), output: samples(), read: map[string]int{}}
}

func (s *scripted) factory() (command, error) { return s.invoke, nil }

// Capture the original preflight before an individual test changes any
// scripted responses. Subsequent reads belong to the final observation.
func (s *scripted) review(c intent.Config) Approval {
	s.t.Helper()
	facts, err := inspect(s.t.Context(), c, s.pin, s.factory)
	if err != nil {
		s.t.Fatal("initial synthetic inspection failed", err)
	}
	s.read = map[string]int{}
	return s.approve(facts)
}

func (s *scripted) approve(facts Facts) Approval {
	return Approval{Facts: facts, Verify: func(ctx context.Context) error {
		s.t.Helper()
		s.verified++
		if ctx.Err() != nil || s.verified != 1 || s.writes != 0 || s.read[bootIDs] != 2 || s.read[status] != 2 || len(s.read) != len(s.output) {
			s.t.Fatal("reservation verified outside the final handoff")
		}
		return nil
	}}
}

func (s *scripted) invoke(ctx context.Context, in []byte, args ...string) ([]byte, []byte, error) {
	s.t.Helper()
	if ctx.Err() != nil {
		s.t.Fatal("invoked a command after cancellation")
	}
	if s.verified != 0 && args[0] != "apply-config" {
		s.t.Fatal("another command intervened after approval")
	}
	if slices.Equal(args, []string{"version", "--client", "--short"}) && in == nil {
		return []byte("Client:\nTalos v1.14.8\n"), nil, nil
	}
	pinned := []string{"--talosconfig", "/dev/null", "--nodes", s.host, "--endpoints", s.host, "--insecure", "--cert-fingerprint", s.pin}
	if len(args) <= len(pinned) || !slices.Equal(args[len(args)-len(pinned):], pinned) {
		s.t.Fatal("remote command was not bound to the exact console key and host")
	}
	args = args[:len(args)-len(pinned)]
	key := args[0]
	switch key {
	case "version":
		if !slices.Equal(args, []string{"version", "--json"}) {
			s.t.Fatal("unexpected server version command")
		}
	case "get":
		if len(args) != 6 || args[2] != "--namespace" || args[4] != "--output" || args[5] != "json" {
			s.t.Fatal("unexpected resource command")
		}
		key = args[1]
		if _, ok := s.output[key]; !ok {
			s.t.Fatal("unexpected read")
		}
		if key != systemDisks && s.output[key] != "" && !strings.Contains(samples()[key], `"namespace":"`+args[3]+`"`) {
			s.t.Fatal("unexpected namespace")
		}
	case "apply-config":
		s.writes++
		if s.writes != 1 || s.verified != 1 || !slices.Equal(args, []string{"apply-config", "--mode", "auto", "--file", "/dev/stdin"}) ||
			!bytes.Equal(in, s.payload) || s.read[bootIDs] != 2 || s.read[status] != 2 || len(s.read) != len(s.output) {
			s.t.Fatal("unexpected installation retry, payload, mode or preflight")
		}
		if s.override == nil {
			return nil, []byte(ack), nil
		}
	default:
		s.t.Fatal("unexpected command")
	}
	if key != "apply-config" && in != nil {
		s.t.Fatal("private input sent to a read command")
	}
	s.read[key]++
	if s.override != nil {
		out, diag, err := s.override(key, s.read[key], s.output[key])
		return []byte(out), []byte(diag), err
	}
	return []byte(s.output[key]), nil, nil
}

// The business rules inside VerifySingle have their own tests. The seam
// below checks that the handoff verifies exactly the bytes it will transmit.
func verify(c intent.Config, installer string, raw []byte) error {
	r, err := artifacts.Select(c.Cluster.Talos, c.Machines["beacon"].Arch)
	if err != nil || r.Installer != installer || string(raw) != private {
		return errors.New(private)
	}
	return nil
}

func TestPinnedReadAndSingleApply(t *testing.T) {
	c, pin := request(t)
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			m := c.Machines["beacon"]
			if arch == "arm64" {
				m.Arch, m.Firmware = "arm64", "uefi"
			}
			c.Machines["beacon"] = m
			s := fixture(t, pin)
			s.output["version"] = strings.Replace(s.output["version"], "amd64", arch, 1)
			c.Cluster.Trust.Pending = intent.Booting
			f, err := inspect(t.Context(), c, pin, s.factory)
			if err != nil || f.Identity != m.Identity || f.Arch != arch || f.BootID != bootID || f.Name != "beacon" || f.PrefixLength != 32 ||
				f.Link != "ens3" || f.Address != address || f.AdminIPv4 != admin || f.Gateway != "192.0.2.1" || f.Partitions != 1 || s.writes != 0 {
				t.Fatal("incomplete or incorrect evidence", err)
			}
			if err := apply(t.Context(), c, pin, []byte(private), s.factory, verify, s.approve(f)); !errors.Is(err, ErrRequest) {
				t.Fatal("booting checkpoint authorized an install")
			}
			c.Cluster.Trust.Pending = intent.Installing
			s.read = map[string]int{}
			data := []byte(private)
			if err := apply(t.Context(), c, pin, data, s.factory, verify, s.approve(f)); err != nil || s.writes != 1 || string(data) != private {
				t.Fatal("installation failed", err)
			}
		})
	}
}

func TestRejectedBeforeNetwork(t *testing.T) {
	c, pin := request(t)
	deny := func() (command, error) { t.Fatal("selected CLI for an invalid target"); return nil, nil }
	for _, invalid := range []string{"", pin + "\n", pin + "," + pin, pin[:43], "sha256:" + pin, base64.StdEncoding.EncodeToString(make([]byte, 32))} {
		if f, err := inspect(t.Context(), c, invalid, deny); !errors.Is(err, ErrRequest) || f != (Facts{}) {
			t.Fatal("accepted invalid fingerprint")
		}
	}
	for _, phase := range []string{"", intent.Prepared, intent.StartingEtcd, "UNPRINTABLE"} {
		c.Cluster.Trust.Pending = phase
		if _, err := inspect(t.Context(), c, pin, deny); !errors.Is(err, ErrRequest) {
			t.Fatal("invalid checkpoint")
		}
	}
	c.Cluster.Trust.Pending = intent.Installing
	s := fixture(t, pin)
	approval := s.review(c)
	if err := apply(t.Context(), c, pin, []byte(private), s.factory, verifyPayload, approval); !errors.Is(err, ErrConfiguration) || len(s.read) > 0 || s.writes != 0 {
		t.Fatal("malformed configuration reached a network operation")
	}
	for _, raw := range [][]byte{nil, make([]byte, intent.MaxDocument+1)} {
		if err := apply(t.Context(), c, pin, raw, deny, verify, approval); !errors.Is(err, ErrConfiguration) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := inspect(ctx, c, pin, deny); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAmbiguousInstallationNeverRetried(t *testing.T) {
	c, pin := request(t)
	for _, tc := range []struct {
		name, out, diag string
		err             error
	}{
		{"disconnect", "", "", errors.New(private)}, {"missing-ack", "", "", nil},
		{"unexpected-stdout", private, ack, nil}, {"extra-warning", "", private + "\n" + ack, nil},
		{"nonzero-with-ack", "", ack, errors.New(private)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t, pin)
			approval := s.review(c)
			s.override = func(key string, n int, out string) (string, string, error) {
				if key == "apply-config" {
					return tc.out, tc.diag, tc.err
				}
				return out, "", nil
			}
			err := apply(t.Context(), c, pin, []byte(private), s.factory, verify, approval)
			if !errors.Is(err, ErrApplyUnconfirmed) || strings.Contains(err.Error(), private) || s.writes != 1 {
				t.Fatal("ambiguous response mishandled")
			}
		})
	}
}

func TestLocalCLIContract(t *testing.T) {
	if _, err := exec.LookPath("talosctl"); err != nil || testing.Short() {
		t.Skip("requires local talosctl v1.14.8")
	}
	run, err := local()
	if err != nil {
		t.Fatal(err)
	}
	version, diag, err := run(t.Context(), nil, "version", "--client", "--short")
	if err != nil || len(diag) != 0 || string(version) != "Client:\nTalos v1.14.8\n" {
		t.Skip("requires local talosctl v1.14.8")
	}
	for _, name := range []string{"version", "get", "apply-config"} {
		help, diag, err := run(t.Context(), nil, name, "--help")
		if err != nil || len(diag) != 0 {
			t.Fatal("local CLI help unavailable")
		}
		for _, arg := range []string{"--insecure", "--nodes", "--endpoints", "--talosconfig", "--cert-fingerprint"} {
			if !bytes.Contains(help, []byte(arg)) {
				t.Fatalf("missing flag %s for %s", arg, name)
			}
		}
	}
}

func TestNoPartialResults(t *testing.T) {
	c, pin := request(t)
	for key := range samples() {
		t.Run(key, func(t *testing.T) {
			s := fixture(t, pin)
			approval := s.review(c)
			s.override = func(k string, n int, out string) (string, string, error) {
				if k == key {
					return out, private, errors.New(private)
				}
				return out, "", nil
			}
			f, err := inspect(t.Context(), c, pin, s.factory)
			if !errors.Is(err, ErrObservation) || !reflect.DeepEqual(f, Facts{}) || strings.Contains(err.Error(), private) {
				t.Fatal("failed query leaked input or partial evidence")
			}
			s.read = map[string]int{}
			if err := apply(t.Context(), c, pin, []byte(private), s.factory, verify, approval); !errors.Is(err, ErrObservation) || s.writes != 0 {
				t.Fatal("read failure authorized installation")
			}
		})
	}
}
