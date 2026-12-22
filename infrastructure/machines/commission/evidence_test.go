package commission

import (
	"errors"
	"strings"
	"testing"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
)

func TestEtcdJoinTimeout(t *testing.T) {
	const joinTimeout = "Failed to run pre stage: failed to build initial etcd cluster: failed to build cluster arguments: 1 error(s) occurred:\n\ttimeout"
	s, f := fixture(t, false)
	mutate(t, f.talos, volumes, `"type":"directory"`, `"type":"directory","mountSpec":{"parentId":"/var/lib","targetPath":"etcd"}`)
	f.talos[mounts] = resource(mounts, "EPHEMERAL", `{"volumeID":"EPHEMERAL","target":"/var","readOnly":false,"detached":false}`) +
		resource(mounts, "service/cri-/var/lib", `{"volumeID":"/var/lib","target":"/var/lib","readOnly":false,"detached":false}`)
	if p, err := s.check(); p != nil || !errors.Is(err, ErrPending) {
		t.Fatal("missing service mount accepted while Preparing", err)
	}
	info := s.serviceInfo
	failure := joinTimeout
	s.serviceInfo = func() (*machine.ServiceInfo, error) {
		svc, err := info()
		if err != nil {
			return nil, err
		}
		svc.State = "Failed"
		svc.Events.Events = append(svc.Events.Events, &machine.ServiceEvent{State: "Failed", Msg: failure, Ts: timestamppb.Now()})
		return svc, nil
	}
	p, err := s.check()
	must(t, err)
	must(t, s.recheck(p))
	failure = "unrelated failure"
	if err := s.recheck(p); !errors.Is(err, ErrUnsafe) {
		t.Fatal("accepted unrelated failure", err)
	}
	failure = joinTimeout
	mutate(t, f.talos, mounts, `"target":"/var/lib"`, `"target":"/elsewhere"`)
	if err := s.recheck(p); !errors.Is(err, ErrUnsafe) {
		t.Fatal("accepted missing parent mount", err)
	}
	mutate(t, f.talos, mounts, "/elsewhere", "/var/lib")
	mutate(t, f.talos, etcdDir, " .\n", " .\nmember\n")
	if err := s.bootstrap(p, currentReservation); err == nil || f.dispatch.Load() != 0 {
		t.Fatal("dispatched after etcd data appeared")
	}
}

func TestEtcdStartupObservations(t *testing.T) {
	s, f := fixture(t, false)
	mutate(t, f.talos, etcdStatus, "Waiting for volumes", "Checking storage")
	mutate(t, f.talos, etcdStatus, "Starting service", "Starting etcd")
	mutate(t, f.talos, etcdStatus, "Running pre state", "Preparing etcd")
	_, err := s.check()
	must(t, err)
	f.talos[members] = resource(members, "local", `{"memberID":"0badc0ffee123456"}`)
	if p, err := s.check(); p != nil || !errors.Is(err, ErrEtcdActive) {
		t.Fatal("existing member while Kubernetes is starting", err)
	}
}

func mutate(t *testing.T, m map[string]string, key, before, after string) {
	t.Helper()
	if !strings.Contains(m[key], before) {
		t.Fatalf("fixture missing expected field in %s", key)
	}
	m[key] = strings.Replace(m[key], before, after, 1)
}

func TestContradictoryOrStaleEvidence(t *testing.T) {
	for _, test := range []struct{ name, key, before, after string }{
		{"bad boot", boots, bootID, "invalid"},
		{"wrong API node", boots, ip, "192.0.2.11"},
		{"duplicate top-level key", boots, `"node":`, `"node":"other","node":`},
		{"duplicate spec key", boots, `"bootID":`, `"bootid":"other","bootID":`},
		{"wrong type", boots, boots, roles},
		{"wrong namespace", boots, `"namespace":"runtime"`, `"namespace":"other"`},
		{"tearing down", boots, "running", "tearingDown"},
		{"version", "version --json", "v1.14.8", "v1.14.9"},
		{"architecture", "version --json", "amd64", "arm64"},
		{"platform", "version --json", "metal", "container"},
		{"RBAC", "version --json", "true", "false"},
		{"version error", "version --json", `"features":`, `"metadata":{"error":"SECRET"},"features":`},
		{"old image", install, "@sha256:", "@sha256:0000"},
		{"failed install", install, "installed", "failed"},
		{"error on success", install, `"image":`, `"error":"SECRET","image":`},
		{"worker", roles, "controlplane", "worker"},
		{"hostname", hosts, "example", "other"},
		{"uuid", info, hardwareID, namespaceID},
		{"firmware", firmware, "dmi", "efi"},
		{"unidentified firmware", firmware, "acpi", "unknown"},
		{"MAC", links, "02:00:00:00:00:10", "02:00:00:00:00:aa"},
		{"different interface", links, "enp1s0", "enp2s0"},
		{"link down", links, `"up"`, `"down"`},
		{"wrong uplink", addrs, `"linkName":"enp1s0"`, `"linkName":"enp3s0"`},
		{"wrong address", addrs, `"address":"192.0.2.10/32"`, `"address":"192.0.2.15/32"`},
		{"boot disk", system, `"diskID":"vda"`, `"diskID":"vdb"`},
		{"capacity", disks, "8589934592", "8589934593"},
		{"readonly", disks, `"readonly":false`, `"readonly":true`},
		{"optical", disks, `"cdrom":false`, `"cdrom":true`},
		{"missing writable flag", disks, `"readonly":false,`, ""},
		{"failed volume", volumes, "ready", "failed"},
		{"foreign partition", volumes, "vda5", "sda5"},
		{"partition alias", volumes, "vda5", "vda6"},
		{"wrong volume type", volumes, "directory", "partition"},
		{"wrong mount", mounts, "/var/lib/etcd", "/other"},
		{"detached", mounts, `"detached":false`, `"detached":true`},
		{"readonly mount", mounts, `"readOnly":false`, `"readOnly":true`},
		{"no clock sync", clocks, `"syncDisabled":false`, `"syncDisabled":true`},
		{"maintenance", status, "booting", "maintenance"},
		{"missing service condition", status, "services", "other"},
		{"contradictory status", status, "etcd not running", "etcd not healthy"},
		{"already ready", status, `"ready":false`, `"ready":true`},
		{"etcd override", specs, `"extraArgs":{}`, `"extraArgs":{"data-dir":["/elsewhere"]}`},
		{"etcd extra peer", specs, `["192.0.2.10"]`, `["192.0.2.10","192.0.2.11"]`},
		{"etcd different host", specs, "example", "other"},
		{"running", etcdStatus, "Preparing", "Running"},
		{"restarting", etcdStatus, "Running pre state", "Creating service runner"},
		{"previous attempt", etcdStatus, "Waiting for volumes", "Bootstrap requested"},
		{"stale event", etcdStatus, "[Waiting]", "[Finished]"},
		{"known health", etcdStatus, "?", "OK"},
		{"wrong service node", etcdStatus, ip, "192.0.2.23"},
		{"restore snapshot", "ls /var/lib", "kubelet", "etcd.snapshot"},
		{"missing mount path", "ls /var/lib", "etcd", "elsewhere"},
		{"root symlink", "ls --type d /var/lib", "etcd", "elsewhere"},
		{"malformed event", etcdStatus, "14s ago", "bogus ago"},
		{"missing start", etcdStatus, "[Starting]: Starting service", "[Waiting]: Waiting for startup"},
		{"malformed timestamp", etcdDir, "03:54:02", "malformed"},
		{"wrong ls node", etcdDir, ip, "192.0.2.13"},
		{"symlink", etcdDir, "drwx------", "lrwxrwxrwx"},
		{"not etcd owner", etcdDir, "60 60", "0 0"},
		{"unexpected SELinux label", etcdDir, "etcd_data_t", "unconfined_t"},
		{"unexpected files", etcdDir, " .\n", " .\nmember\n"},
		{"unreadable directory", etcdDir, " .\n", " ./lost+found\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, f := fixture(t, false)
			mutate(t, f.talos, test.key, test.before, test.after)
			p, err := s.check()
			if p != nil || err == nil || errors.Is(err, ErrPending) || strings.Contains(err.Error(), "SECRET") || f.dispatch.Load() != 0 {
				t.Fatal("contradiction accepted", err)
			}
		})
	}
}

func TestRefuseFalseAbsence(t *testing.T) {
	for _, key := range []string{services, members, etcdStatus, etcdDir, "ls /var/lib", mounts} {
		t.Run(key, func(t *testing.T) {
			s, f := fixture(t, false)
			delete(f.talos, key)
			if p, err := s.check(); p != nil || !errors.Is(err, ErrPending) {
				t.Fatal("failed command treated as absence", err)
			}
		})
	}
	for _, key := range []string{links, system, services, members, etcdDir, etcdStatus, boots} {
		t.Run("ambiguous "+key, func(t *testing.T) {
			s, f := fixture(t, false)
			switch key {
			case services:
				f.talos[key] += resource(services, "etcd", `{"running":true,"healthy":false,"unknown":true}`)
			case members:
				f.talos[key] += resource(members, "local", `{"memberID":"0badc0ffee123456"}`)
			case etcdStatus, etcdDir:
				f.talos[key] = ""
			default:
				f.talos[key] += f.talos[key]
			}
			if p, err := s.check(); p != nil || err == nil {
				t.Fatal("ambiguous state accepted", err)
			}
		})
	}
}

func TestPolling(t *testing.T) {
	for _, tc := range []struct{ key, from, to string }{
		{install, "installed", "waiting-for-reboot"},
		{install, "installed", "installing"},
		{volumes, "ready", "waiting"},
		{clocks, `"synced":true`, `"synced":false`},
		{etcdStatus, "Preparing", "Waiting"},
	} {
		s, f := fixture(t, false)
		mutate(t, f.talos, tc.key, tc.from, tc.to)
		if p, err := s.check(); p != nil || !errors.Is(err, ErrPending) {
			t.Fatal(tc.key, err)
		}
	}
}

func TestCommissioningWaitsForScheduling(t *testing.T) {
	s, f := fixture(t, true)
	mutate(t, f.kube, mainNode, `"taints":`, `"unschedulable":true,"taints":`)
	if uid, err := s.ready(); uid != "" || !errors.Is(err, ErrPending) || !strings.Contains(err.Error(), "example is cordoned") {
		t.Fatal("expected a named maintenance diagnostic", uid, err)
	}
}

func TestRejectFalseReadiness(t *testing.T) {
	for _, test := range []struct{ name, key, before, after string }{
		{"waiting status", status, `"ready":true`, `"ready":false`},
		{"unmet conditions", status, "[]", `[{"name":"pending"}]`},
		{"etcd health", services, `"etcd","namespace":"runtime","phase":"running"},"spec":{"running":true,"healthy":true`, `"etcd","namespace":"runtime","phase":"running"},"spec":{"running":true,"healthy":false`},
		{"local member", members, "0badc0ffee123456", "0000000000000000"},
		{"inconsistent member", "etcd members", "0badc0ffee123456", "0badc0ffee123457"},
		{"learner", "etcd members", "false", "true"},
		{"additional voter", "etcd members", "false", "false\nsecond voter"},
		{"wrong peer port", "etcd members", "2380", "3380"},
		{"wrong client", "etcd members", "https:", "http:"},
		{"readiness", "/readyz", "ok", "not ready"},
		{"release", "/version", versions.Kubernetes, "v1.37.0"},
		{"namespace kind", mainNS, "Namespace", "Pod"},
		{"namespace uid", mainNS, namespaceID, "bad"},
		{"namespace inactive", mainNS, "Active", "Terminating"},
		{"namespace deleting", mainNS, `"uid":`, `"deletionTimestamp":"now","uid":`},
		{"node deleting", mainNode, `"uid":`, `"deletionTimestamp":"now","uid":`},
		{"pagination", mainNode, `"metadata":{}`, `"metadata":{"continue":"SECRET"}`},
		{"missing taint", mainNode, "NoSchedule", "PreferNoSchedule"},
		{"wrong label", mainNode, "node-role.kubernetes.io/control-plane", "worker"},
		{"kubelet", mainNode, versions.Kubernetes, "v1.37.0"},
		{"node IP", mainNode, ip, "192.0.2.25"},
		{"node identity", mainNode, hardwareID, namespaceID},
		{"old boot", mainNode, bootID, namespaceID},
		{"node health", mainNode, "True", "False"},
		{"node pressure", mainNode, "False", "True"},
		{"duplicate condition", mainNode, "DiskPressure", "MemoryPressure"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, f := fixture(t, true)
			data := f.talos
			if strings.HasPrefix(test.key, "/") {
				data = f.kube
			}
			mutate(t, data, test.key, test.before, test.after)
			if uid, err := s.ready(); uid != "" || err == nil || strings.Contains(err.Error(), "SECRET") || f.dispatch.Load() != 0 {
				t.Fatal("unsafe UID", err)
			}
		})
	}
	for _, changeBoot := range []bool{false, true} {
		s, f := fixture(t, true)
		old := s.kube
		s.kube = func(path string) ([]byte, error) {
			data, err := old(path)
			if path == mainNS {
				if changeBoot {
					f.talos[boots] = strings.ReplaceAll(f.talos[boots], bootID, namespaceID)
				} else {
					f.kube[mainNS] = strings.ReplaceAll(f.kube[mainNS], namespaceID, bootID)
				}
			}
			return data, err
		}
		if uid, err := s.ready(); uid != "" || !errors.Is(err, ErrIdentity) {
			t.Fatal("inconsistent readback", err)
		}
	}
}

func TestWholeDiskPaths(t *testing.T) {
	for _, test := range []struct {
		disk, path string
		valid      bool
	}{
		{"vda", "vda1", true}, {"sda", "sda25", true}, {"nvme0n1", "nvme0n1p2", true}, {"mmcblk0", "mmcblk0p5", true},
		{"vda", "vda", false}, {"vda", "vdaa1", false}, {"vda", "vda0", false}, {"vda", "vda-1", false}, {"vda", "vda+1", false},
		{"vda", "vda01", false}, {"vda", "vda1/../vda2", false}, {"nvme0n1", "nvme0n12", false},
	} {
		if partition("/dev/"+test.disk, "/dev/"+test.path) != test.valid {
			t.Fatal(test)
		}
	}
}
