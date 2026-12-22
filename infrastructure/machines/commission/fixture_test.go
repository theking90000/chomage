package commission

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"
	"golang.org/x/crypto/ssh"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
)

const (
	ip          = "192.0.2.10"
	hardwareID  = "e5182f73-305f-434e-aab3-f4588702e271"
	bootID      = "e0a00750-6de1-483b-8273-2511f68ac4eb"
	namespaceID = "a0501563-59bc-46e7-9af0-138d8fa1ca80"
	mainNode    = "/api/v1/nodes"
	mainNS      = "/api/v1/namespaces/kube-system"
	etcdDir     = "ls --long /var/lib/etcd"
	etcdStatus  = "service etcd status"
	firmware    = "ls /sys/firmware"
)

func inventory(t *testing.T) instance.Config {
	t.Helper()
	pub, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x55}, 32)).Public())
	if err != nil {
		t.Fatal(err)
	}
	c := instance.Config{
		Cluster: instance.Cluster{
			Name: "synthetic", Talos: versions.Talos, Kubernetes: versions.Kubernetes, Flux: versions.Flux,
			Trust: instance.Trust{TalosCA: "sha256:" + strings.Repeat("a", 64), KubernetesCA: "sha256:" + strings.Repeat("b", 64), Pending: instance.Installing},
		},
		GitOps: &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main"},
		Machines: map[string]coreapi.Machine{"first": {
			Hostname: "example", Role: "controlplane", Address: ip, Arch: "amd64", Firmware: "bios",
			Identity:     coreapi.Identity{UUID: hardwareID, MAC: "02:00:00:00:00:10", Disk: "/dev/vda", Bytes: 8 << 30},
			Provisioning: &coreapi.Provisioning{Address: ip, User: "debian", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), Link: "enp1s0", AdminIPv4: "198.51.100.40/32"},
		}},
	}
	if err := c.ValidateCredentials(); err != nil {
		t.Fatal(err)
	}
	return c
}

func resource(kind, id, spec string) string {
	return fmt.Sprintf(`{"node":%q,"metadata":{"type":%q,"id":%q,"namespace":%q,"phase":"running"},"spec":%s}`, ip, kind, id, namespace(kind), spec) + "\n"
}

type transcript struct {
	talos, kube     map[string]string
	dispatch, reads atomic.Int32
}

func fixture(t *testing.T, ready bool) (*session, *transcript) {
	t.Helper()
	c := inventory(t)
	m, h, err := target(c, instance.Installing)
	if err != nil {
		t.Fatal(err)
	}
	release, err := artifacts.Select(artifacts.Version, m.Arch)
	if err != nil {
		t.Fatal(err)
	}
	f := &transcript{talos: map[string]string{
		"version --json": `{"version":{"os":"linux","arch":"amd64","tag":"v1.14.8"},"features":{"rbac":true},"platform":{"mode":"metal","name":"metal"}}`,
		firmware:         ".\nacpi\ndmi\n",
		boots:            resource(boots, "boot-id", `{"bootID":"`+bootID+`"}`),
		install:          resource(install, "unattended-install", `{"phase":"installed","image":"`+release.Installer+`"}`),
		status:           resource(status, "machine", `{"stage":"booting","status":{"ready":false,"unmetConditions":[{"name":"services","reason":"kubelet not running, etcd not running"},{"name":"nodeReady","reason":"node is not registered"}]}}`),
		clocks:           resource(clocks, "node", `{"synced":true,"syncDisabled":false}`),
		roles:            resource(roles, "machine-type", `"controlplane"`),
		hosts:            resource(hosts, "hostname", `{"hostname":"example"}`),
		info:             resource(info, "systeminformation", `{"uuid":"`+hardwareID+`"}`),
		links:            resource(links, "enp1s0", `{"hardwareAddr":"02:00:00:00:00:10","operationalState":"up"}`),
		addrs:            resource(addrs, "enp1s0/192.0.2.10/32", `{"address":"192.0.2.10/32","linkName":"enp1s0"}`),
		system:           resource(system, "system-disk", `{"devPath":"/dev/vda","diskID":"vda"}`),
		disks:            resource(disks, "vda", `{"size":8589934592,"dev_path":"/dev/vda","readonly":false,"cdrom":false}`),
		volumes: resource(volumes, "STATE", `{"phase":"ready","type":"partition","location":"/dev/vda5","parentLocation":"/dev/vda"}`) +
			resource(volumes, "EPHEMERAL", `{"phase":"ready","type":"partition","location":"/dev/vda6","parentLocation":"/dev/vda"}`) +
			resource(volumes, "ETCD", `{"phase":"ready","type":"directory"}`),
		mounts:                 resource(mounts, "service/etcd-ETCD", `{"volumeID":"ETCD","requester":"service/etcd","target":"/var/lib/etcd","readOnly":false,"detached":false}`),
		specs:                  resource(specs, "etcd", `{"name":"example","advertisedAddresses":["192.0.2.10"],"extraArgs":{}}`),
		services:               resource(services, "apid", `{"running":true,"healthy":true,"unknown":false}`),
		members:                "",
		etcdStatus:             "NODE   192.0.2.10\nID  etcd\nSTATE   Preparing\nHEALTH   ?\nEVENTS  [Preparing]: Running pre state (14s ago)\n   [Waiting]: Waiting for volumes (15s ago)\n   [Starting]: Starting service (15s ago)\n",
		"ls /var/lib":          ".\netcd\nkubelet\n",
		"ls --type d /var/lib": ".\netcd\nkubelet\n",
		etcdDir:                "NODE MODE UID GID SIZE(B) LASTMOD LABEL NAME\n192.0.2.10 drwx------ 60 60 6 Jan  3 03:54:02 system_u:object_r:etcd_data_t:s0 .\n",
		"bootstrap":            "",
	}}
	if ready {
		f.talos[status] = resource(status, "machine", `{"stage":"running","status":{"ready":true,"unmetConditions":[]}}`)
		f.talos[services] += resource(services, "etcd", `{"running":true,"healthy":true,"unknown":false}`)
		f.talos[members] = resource(members, "local", `{"memberID":"0badc0ffee123456"}`)
		f.talos["etcd members"] = "NODE ID HOSTNAME PEER URLS CLIENT URLS LEARNER\n192.0.2.10 0badc0ffee123456 example https://192.0.2.10:2380 https://192.0.2.10:2379 false\n"
		f.kube = map[string]string{
			"/readyz": "ok\n", "/version": `{"gitVersion":"v1.37.1"}`,
			mainNS: `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"` + namespaceID + `"},"status":{"phase":"Active"}}`,
			mainNode: `{"apiVersion":"v1","kind":"NodeList","metadata":{},"items":[{
      "metadata":{"name":"example","uid":"3cd5fc38-d774-4af4-87c3-a8c7c3655ad1",
      "labels":{"node-role.kubernetes.io/control-plane":"","kubernetes.io/hostname":"example","kubernetes.io/arch":"amd64"}},
      "spec":{"taints":[{"key":"node-role.kubernetes.io/control-plane","effect":"NoSchedule"}]},
      "status":{"addresses":[{"type":"InternalIP","address":"192.0.2.10"}],
      "nodeInfo":{"architecture":"amd64","systemUUID":"` + hardwareID + `","bootID":"` + bootID + `","operatingSystem":"linux","kubeletVersion":"v1.37.1"},
      "conditions":[{"type":"Ready","status":"True"},{"type":"MemoryPressure","status":"False"},{"type":"PIDPressure","status":"False"},{"type":"DiskPressure","status":"False"}]}}]}`,
		}
	}
	s := &session{ctx: t.Context(), m: m, binding: binding{intent: h},
		talos: func(key string) ([]byte, error) {
			f.reads.Add(1)
			if key == "version" {
				key = "version --json"
			}
			if key == "firmware" {
				key = firmware
			}
			raw, ok := f.talos[key]
			if !ok {
				return nil, ErrPending
			}
			if key == firmware {
				return json.Marshal(strings.Fields(raw))
			}
			return []byte(raw), nil
		},
		dispatch: func() error {
			f.dispatch.Add(1)
			if raw, ok := f.talos["bootstrap"]; !ok || raw != "" {
				return ErrAmbiguous
			}
			return nil
		},
		kube: func(path string) ([]byte, error) {
			f.reads.Add(1)
			raw, ok := f.kube[path]
			if !ok {
				return nil, ErrPending
			}
			return []byte(raw), nil
		}}
	s.voters = func() ([]*machine.EtcdMember, error) {
		f.reads.Add(1)
		fields := strings.Fields(f.talos["etcd members"])
		if len(fields) != 14 || fields[8] != s.m.nodeIP {
			return nil, ErrIdentity
		}
		id, err := strconv.ParseUint(fields[9], 16, 64)
		return []*machine.EtcdMember{{Id: id, Hostname: fields[10], PeerUrls: []string{fields[11]}, ClientUrls: []string{fields[12]}, IsLearner: fields[13] != "false"}}, err
	}
	s.serviceInfo = func() (*machine.ServiceInfo, error) {
		f.reads.Add(1)
		raw, ok := f.talos[etcdStatus]
		if !ok {
			return nil, ErrPending
		}
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		if len(lines) < 5 || strings.Join(strings.Fields(lines[0]), " ") != "NODE "+s.m.nodeIP {
			return nil, ErrUnsafe
		}
		svc := &machine.ServiceInfo{Id: "etcd", State: strings.Fields(lines[2])[1], Health: &machine.ServiceHealth{Unknown: strings.Contains(lines[3], "?")}, Events: &machine.ServiceEvents{}}
		// The fixture is talosctl output. Restore the API's chronological order.
		slices.Reverse(lines[4:])
		for _, line := range lines[4:] {
			state, text, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(line, "EVENTS ")), "["), "]: ")
			msg, age, _ := strings.Cut(text, " (")
			if _, e := time.ParseDuration(strings.TrimSuffix(age, " ago)")); !ok || e != nil {
				return nil, ErrUnsafe
			}
			svc.Events.Events = append(svc.Events.Events, &machine.ServiceEvent{State: state, Msg: msg, Ts: timestamppb.Now()})
		}
		return svc, nil
	}
	s.files = func(root string) ([]*machine.FileInfo, error) {
		f.reads.Add(1)
		if root == "/var/lib" {
			raw, ok := f.talos["ls /var/lib"]
			if !ok {
				return nil, ErrPending
			}
			var out []*machine.FileInfo
			for _, name := range strings.Fields(raw) {
				e := &machine.FileInfo{RelativeName: name}
				if strings.Contains(f.talos["ls --type d /var/lib"], "\n"+name+"\n") {
					e.Mode = uint32(os.ModeDir)
				}
				out = append(out, e)
			}
			return out, nil
		}
		raw, ok := f.talos[etcdDir]
		if !ok {
			return nil, ErrPending
		}
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		if len(lines) != 2 {
			return nil, nil
		}
		row := strings.Fields(lines[1])
		if len(row) != 10 || row[0] != s.m.nodeIP {
			return nil, nil
		}
		info := &machine.FileInfo{RelativeName: row[9], Xattrs: []*machine.Xattr{{Name: "security.selinux", Data: []byte(row[8])}}}
		if row[1] == "drwx------" {
			info.Mode = uint32(os.ModeDir | 0700)
		}
		if row[2] == "60" {
			info.Uid = 60
		}
		if row[3] == "60" {
			info.Gid = 60
		}
		if _, e := time.Parse("Jan 2 15:04:05", strings.Join(row[5:8], " ")); e == nil {
			info.Modified = 1
		}
		return []*machine.FileInfo{info}, nil
	}
	return s, f
}
