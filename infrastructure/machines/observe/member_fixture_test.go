package observe

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"golang.org/x/crypto/ssh"
	"strings"
	"sync"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const (
	hubIP      = "192.0.2.10"
	hubNodeIP  = "10.68.0.1"
	eastIP     = "10.68.0.2"
	westIP     = "10.68.0.3"
	westBoot   = "7127637a-7789-4bb3-b366-000000000003"
	bootQuery  = "get BootIDs.runtime.talos.dev --output json"
	imageQuery = "get UnattendedInstallStatuses.runtime.talos.dev --output json"
	voterQuery = "get EtcdMembers.etcd.talos.dev --output json"
	systemPath = "/api/v1/namespaces/kube-system"
	nodesPath  = "/api/v1/nodes?limit=100"
	podsPath   = "/api/v1/pods?limit=100"
)

type memberFake struct {
	t         *testing.T
	mu        sync.Mutex
	talosData map[string]map[string]string
	kubeData  map[string]string
	calls     []string
	alter     func(ip, key, value string) string
}

func (f *memberFake) read(ip, key string, data map[string]string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.TrimSpace(ip+" "+key))
	f.mu.Unlock()
	v, ok := data[key]
	if !ok {
		f.t.Fatalf("unexpected member read %s %s", ip, key)
	}
	if f.alter != nil {
		v = f.alter(ip, key, v)
	}
	if v == "" {
		return nil, ErrRead
	}
	return []byte(v), nil
}

func (f *memberFake) talos(_ context.Context, ip string, kind string) ([]byte, error) {
	b, err := f.read(ip, fixtureKey(kind), f.talosData[ip])
	return fixtureResponse(ip, kind, b, err)
}

func (f *memberFake) kube(_ context.Context, path string) ([]byte, error) {
	return f.read("", path, f.kubeData)
}

func mustMember(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func memberIntent(t *testing.T, phase string) instance.Config {
	t.Helper()
	c, _ := tunnelReady(t)
	for i, name := range []string{"beacon", "east", "west"} {
		m := c.Machines["beacon"]
		host, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{byte(i + 1)}, 32)).Public())
		mustMember(t, err)
		m.Provisioning = &coreapi.Provisioning{User: "debian", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host))), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
		m.Hostname = "talos-" + name
		if i != 0 {
			m.Role, m.Arch, m.Firmware = "worker", "arm64", "uefi"
			m.Address = fmt.Sprintf("192.168.10.%d", 10+i)
			m.Identity.UUID = fmt.Sprintf("59e927e5-2450-46c9-8682-%012d", i)
			m.Identity.MAC = fmt.Sprintf("02:00:00:00:00:%d", 10+i)
			key, err := networking.PublicKey(bytes.Repeat([]byte{byte(0x60 + i)}, 32))
			mustMember(t, err)
			address := fmt.Sprintf("10.68.0.%d", i+1)
			c.Tunnel.Peers[name] = networkplan.WireGuardPeer{Address: address, PublicKey: key}
			c.Tunnel.Members[address] = networkingapi.NetworkMember{Machine: name, Address: address}
		}
		m.Provisioning.Address = m.Address
		c.Machines[name] = m
	}
	c.Machines["ahead"] = coreapi.Machine{Role: "worker", Address: "192.168.10.13"}
	c.Cluster.Trust.Pending, c.Cluster.Trust.Joining = phase, "west"
	mustMember(t, c.ValidateCredentials())
	return c
}

func memberViews(t *testing.T, c instance.Config) (instance.Config, instance.Config) {
	t.Helper()
	prior, desired, err := c.JoinNetworks()
	mustMember(t, err)
	return prior, desired
}

func extensionCheck(t *testing.T, c instance.Config, extended map[string]bool) memberCheck {
	t.Helper()
	m, err := reconcile.NewMembers(c, extended)
	mustMember(t, err)
	return memberCheck{members: m}
}

func buildCheck(t *testing.T, c instance.Config, extended map[string]bool) memberCheck {
	t.Helper()
	var joining string
	if c.Cluster.Trust.Pending == instance.Installing && extended == nil {
		joining = c.Cluster.Trust.Joining
		_, c = memberViews(t, c)
	}
	m, err := reconcile.NewMembers(c, extended)
	mustMember(t, err)
	return memberCheck{members: m, joining: joining}
}

// Each address has its own transcript. An accidental use of the management
// address for a spoke, any Flux read, or any write fails the test.
func memberTranscript(t *testing.T, c instance.Config) *memberFake {
	t.Helper()
	_, base := tunnelReady(t)
	f := &memberFake{t: t, talosData: map[string]map[string]string{}, kubeData: map[string]string{
		systemPath: `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"` + c.Cluster.Trust.SystemUID + `"},"status":{"phase":"Active"}}`,
		"/version": base.ks["/version"], "/readyz": "ok", podsPath: `{"apiVersion":"v1","kind":"PodList","items":[]}`,
	}}
	nodes := []string{}
	for i, name := range c.Names() {
		m := c.Machines[name]
		ip := c.NodeAddress(name)
		d := map[string]string{}
		f.talosData[ip] = d
		replace := strings.NewReplacer(hubNodeIP, ip, "59e927e5-2450-46c9-8682-07af5d6e0fd8", m.Identity.UUID, "talos-alpha", m.Hostname, "controlplane", m.Role, "123abc", "123abc123abc123a")
		for key, value := range base.ts {
			if (key == "etcd members" || key == observedListeners || key == "get services --output json") && m.Role == "worker" {
				continue
			}
			d[key] = replace.Replace(value)
		}
		record := func(kind, ns, id, spec string) string {
			return fmt.Sprintf(`{"node":%q,"metadata":{"type":%q,"namespace":%q,"phase":"running","id":%q},"spec":%s}`, ip, kind, ns, id, spec)
		}
		boot := fmt.Sprintf("7127637a-7789-4bb3-b366-%012d", i+1)
		d[bootQuery] = record("BootIDs.runtime.talos.dev", "runtime", "boot-id", `{"bootID":"`+boot+`"}`)
		d["version --json"] = fmt.Sprintf(`{"metadata":{"hostname":%q},"version":{"os":"linux","tag":"v1.14.8","arch":%q},"platform":{"mode":"metal","name":"metal"},"features":{"rbac":true}}`, ip, m.Arch)
		controlLabel := ""
		if name == c.Tunnel.Hub {
			controlLabel = `"node-role.kubernetes.io/control-plane":"",`
			d[voterQuery] = record("EtcdMembers.etcd.talos.dev", "etcd", "local", `{"memberID":"123abc123abc123a"}`)
		} else {
			d["ls /sys/firmware"] = ".\nefi\n"
			d["get volumestatus --output json"] = strings.Join(strings.Split(d["get volumestatus --output json"], "\n")[:2], "\n")
			if name == "west" {
				release, err := artifacts.Select(c.Cluster.Talos, m.Arch)
				mustMember(t, err)
				d[imageQuery] = record("UnattendedInstallStatuses.runtime.talos.dev", "runtime", "unattended-install", `{"phase":"installed","image":"`+release.Installer+`"}`)
			}
		}
		d[observedAddresses] = strings.NewReplacer(hubNodeIP, ip, hubIP, m.Address).Replace(base.ts[observedAddresses])
		f.setPeers(c, name)
		nodes = append(nodes, fmt.Sprintf(`{"metadata":{"name":%q,"uid":"9127637a-7789-4bb3-b366-%012d","labels":{%s"kubernetes.io/hostname":%q,"kubernetes.io/arch":%q}},"status":{
			"addresses":[{"type":"InternalIP","address":%q}],"allocatable":{"memory":"1Gi"},
			"nodeInfo":{"systemUUID":%q,"bootID":%q,"architecture":%q,"kubeletVersion":"v1.37.1","operatingSystem":"linux"},
			"conditions":[{"type":"Ready","status":"True"},{"type":"MemoryPressure","status":"False"},{"type":"DiskPressure","status":"False"},{"type":"PIDPressure","status":"False"}]}}`,
			m.Hostname, i+1, controlLabel, m.Hostname, m.Arch, ip, m.Identity.UUID, boot, m.Arch))
	}
	f.kubeData[nodesPath] = `{"apiVersion":"v1","kind":"NodeList","items":[` + strings.Join(nodes, ",") + `]}`
	return f
}

func (f *memberFake) setPeers(c instance.Config, name string) {
	hub := c.Tunnel.Hub
	ip := c.NodeAddress(name)
	peers := []networking.PeerStatus{}
	if name == hub {
		op := c.Tunnel.Operator
		peers = append(peers, networking.PeerStatus{PublicKey: op.PublicKey, AllowedIPs: []string{op.Address + "/32"}, PersistentKeepaliveInterval: "0s"})
		for _, other := range c.Names() {
			if other != name {
				p := c.Tunnel.Peers[other]
				peers = append(peers, networking.PeerStatus{PublicKey: p.PublicKey, AllowedIPs: []string{p.Address + "/32"}, PersistentKeepaliveInterval: "0s"})
			}
		}
	} else {
		p := networking.PeerStatus{PublicKey: c.Tunnel.Peers[hub].PublicKey, Endpoint: c.Tunnel.Endpoint, PersistentKeepaliveInterval: "25s"}
		for _, other := range c.Names() {
			if other != name {
				p.AllowedIPs = append(p.AllowedIPs, c.NodeAddress(other)+"/32")
			}
		}
		peers = append(peers, p)
	}
	f.talosData[ip][observedRoutes] = routeTranscript(c, name, ip)
	// Omit the private material field entirely, as in Talos LinkStatus.
	encoded, err := json.Marshal(peers)
	mustMember(f.t, err)
	raw := strings.ReplaceAll(string(encoded), `"PresharedKey":null,`, "")
	link := func(id, spec string) string {
		return fmt.Sprintf(`{"node":%q,"metadata":{"id":%q},"spec":%s}`, ip, id, spec)
	}
	f.talosData[ip][observedLinks] = link("ens3", `{"alias":"uplink0","type":"ether","hardwareAddr":"`+c.Machines[name].Identity.MAC+`","index":2,"operationalState":"up"}`) + "\n" +
		link("wg0", `{"index":7,"type":"nohdr","kind":"wireguard","mtu":1420,"flags":"UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP","operationalState":"unknown","linkState":false,
		"wireguard":{"publicKey":"`+c.Tunnel.Peers[name].PublicKey+`","listenPort":51820,"firewallMark":0,"peers":`+raw+`}}`)
}
