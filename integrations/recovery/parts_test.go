package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const (
	partGuest  = "fb5967e9-ad58-48fb-8564-e3956e4a23de"
	partExport = `cluster:
  id: clusterID
  secret: clusterSecret
secrets:
  bootstraptoken: bootstrapToken
  secretboxencryptionsecret: boxSecret
trustdinfo:
  token: trustdToken
certs:
  etcd:
    crt: etcdCertificate
    key: etcdKey
  k8s:
    crt: kubernetesCertificate
    key: kubernetesKey
  k8saggregator:
    crt: aggregatorCertificate
    key: aggregatorKey
  k8sserviceaccount:
    key: signingKey
  os:
    crt: talosCertificate
    key: talosKey
`
)

func TestPartsIndependentAndLossless(t *testing.T) {
	bundles := map[string][]string{
		"machine": {"ssh", "ssh.pub"}, "flux": {"flux", "flux.pub"},
		"publisher": {"git-writer", "git-writer.pub"}, "dashboard": {"dashboard-writer", "dashboard-writer.pub"},
		"trust": {"authority.json", "known_hosts", "ssh_known_hosts"},
	}
	single := map[string]string{"sops": "sops.agekey", "talos-client": "talosconfig", "kubernetes-client": "kubeconfig"}
	talos := map[string][]string{
		"cluster-id": {"clusterID"}, "cluster-secret": {"clusterSecret"},
		"bootstrap-token": {"bootstrapToken"}, "trustd-token": {"trustdToken"},
		"secretbox-encryption-secret": {"boxSecret"}, "kubernetes-service-account": {"signingKey"},
		"talos-ca": {"talosCertificate", "talosKey"}, "etcd-ca": {"etcdCertificate", "etcdKey"},
		"kubernetes-ca":            {"kubernetesCertificate", "kubernetesKey"},
		"kubernetes-aggregator-ca": {"aggregatorCertificate", "aggregatorKey"},
	}
	wg := map[string][]byte{partGuest: bytes.Repeat([]byte{9}, 32), "operator": bytes.Repeat([]byte{17}, 32)}
	wire, err := json.Marshal(wg)
	must(t, err)
	files := map[string][]byte{"talos-secrets.yaml": []byte(partExport), "wireguard.json": wire}
	for _, group := range bundles {
		for _, file := range group {
			files[file] = []byte(file + "\x00\xff")
		}
	}
	for _, file := range single {
		files[file] = []byte(file + "\r\n")
	}
	original := make(map[string][]byte)
	for file, data := range files {
		original[file] = bytes.Clone(data)
	}
	defer clearKeyParts(original)
	parts, err := splitKeys(files)
	must(t, err)
	if !maps.EqualFunc(original, files, bytes.Equal) || len(parts) != len(bundles)+len(single)+len(talos)+len(wg) {
		t.Fatal("wrong number of keys or modified input")
	}
	clearKeyParts(files)
	for name, group := range bundles {
		var decoded map[string][]byte
		must(t, json.Unmarshal(parts[name], &decoded))
		if len(decoded) != len(group) {
			t.Fatal("unexpected files in grouped key", name)
		}
		for _, file := range group {
			if !bytes.Equal(decoded[file], original[file]) {
				t.Fatal("wrong member in grouped key", name)
			}
		}
		clearKeyParts(decoded)
	}
	for role, file := range single {
		if !bytes.Equal(parts[role], original[file]) {
			t.Fatal("standalone credential changed", role)
		}
	}
	for identity, raw := range wg {
		if !bytes.Equal(raw, parts["wireguard-"+identity]) {
			t.Fatal("wrong WireGuard identity")
		}
	}
	for role, values := range talos {
		for _, value := range values {
			for name, raw := range parts {
				if bytes.Contains(raw, []byte(value)) != (role == name) {
					t.Fatal("secret crossed part boundary", role)
				}
			}
		}
	}
	again, err := splitKeys(original)
	must(t, err)
	defer clearKeyParts(again)
	got, err := joinKeys(parts)
	must(t, err)
	defer clearKeyParts(got)
	if !maps.EqualFunc(again, parts, bytes.Equal) {
		t.Fatal("unstable split or mutated parts")
	}
	clearKeyParts(parts)
	if !maps.EqualFunc(original, got, bytes.Equal) {
		t.Fatal("joined data changed or aliased its input")
	}
}

func TestPartsFormatsAndLimits(t *testing.T) {
	legacy := strings.Replace(partExport, "secretboxencryptionsecret:", "aescbcencryptionsecret:", 1)
	legacy = strings.ReplaceAll(strings.TrimSuffix(legacy, "\n"), "\n", "\r\n")
	wire, err := json.Marshal(map[string][]byte{partGuest: bytes.Repeat([]byte{7}, 32)})
	must(t, err)
	for _, files := range []map[string][]byte{
		{"talos-secrets.yaml": []byte(legacy), "wireguard.json": wire},
		{"ssh": make([]byte, MaxFile), "ssh.pub": make([]byte, MaxFile)},
		{"authority.json": []byte("{}"), "sops.agekey": []byte("synthetic")},
	} {
		parts, err := splitKeys(files)
		must(t, err)
		if files["talos-secrets.yaml"] != nil && (parts["aescbc-encryption-secret"] == nil || parts["secretbox-encryption-secret"] != nil || parts["wireguard-operator"] != nil) {
			t.Fatal("unexpected legacy identity")
		}
		got, err := joinKeys(parts)
		must(t, err)
		clearKeyParts(parts)
		if !maps.EqualFunc(files, got, bytes.Equal) {
			t.Fatal("changed files while reassembling")
		}
		clearKeyParts(got)
	}
}

func TestPartsRotateIndependently(t *testing.T) {
	original, err := splitKeys(map[string][]byte{"talos-secrets.yaml": []byte(partExport)})
	must(t, err)
	defer clearKeyParts(original)
	updated, err := splitKeys(map[string][]byte{
		"talos-secrets.yaml": []byte(strings.Replace(partExport, "etcdKey", "replacementEtcdKey", 1)),
	})
	must(t, err)
	defer clearKeyParts(updated)
	for name, raw := range original {
		if bytes.Equal(raw, updated[name]) == (name == "etcd-ca") {
			t.Fatal("rotation affected the wrong credential")
		}
	}
}

func TestPartsWireGuardCapacity(t *testing.T) {
	keys := map[string][]byte{"operator": bytes.Repeat([]byte{27}, 32)}
	for i := 1; i <= 257; i++ {
		id := fmt.Sprintf("1255d5dc-caec-48c6-bc66-%012x", i)
		keys[id] = bytes.Repeat([]byte{byte(i), byte(i >> 8)}, 16)
		if i < 256 {
			continue
		}
		raw, err := json.Marshal(keys)
		must(t, err)
		parts, err := splitKeys(map[string][]byte{"wireguard.json": raw})
		if i == 257 {
			if parts != nil || err != errFiles {
				t.Fatal("accepted more than 256 machines")
			}
			continue
		}
		must(t, err)
		files, err := joinKeys(parts)
		must(t, err)
		if len(parts) != 257 || !bytes.Equal(raw, files["wireguard.json"]) {
			t.Fatal("lost an identity at full capacity")
		}
		clearKeyParts(parts)
		clearKeyParts(files)
	}
}

func TestSplitKeysRejectsAmbiguousExports(t *testing.T) {
	reject := func(name string, data []byte) {
		t.Helper()
		if parts, err := splitKeys(map[string][]byte{"ssh": []byte(sentinel), name: data}); parts != nil || err != errFiles {
			t.Fatal("invalid files produced a partial result or unsafe error")
		}
	}
	reject("../ssh", []byte(sentinel))
	reject("kubeconfig", make([]byte, MaxFile+1))
	for _, raw := range []string{
		"", "{}", partExport + "---\n", partExport + "unknown: data\n",
		strings.Replace(partExport, "  id:", "  secret:", 1),
		strings.Replace(partExport, "  id:", "    id:", 1),
		strings.Replace(partExport, "clusterID", "&private value", 1),
		strings.Replace(partExport, "clusterSecret", "*private", 1),
		strings.Replace(partExport, "talosKey", "talosKey # "+sentinel, 1),
		strings.Replace(partExport, "  secretboxencryptionsecret: boxSecret\n", "", 1),
		strings.Replace(partExport, "boxSecret", "boxSecret\n  aescbcencryptionsecret: other", 1),
		strings.Replace(partExport, "    key: talosKey\n", "", 1),
	} {
		reject("talos-secrets.yaml", []byte(raw))
	}
	raw := bytes.Repeat([]byte{9}, 32)
	for _, keys := range []map[string][]byte{
		{}, {"operator": raw}, {partGuest: raw[:31]}, {partGuest: make([]byte, 32)},
		{"../ssh": raw}, {strings.ToUpper(partGuest): raw}, {"00000000-0000-0000-0000-000000000000": raw},
	} {
		entry, err := json.Marshal(keys)
		must(t, err)
		reject("wireguard.json", entry)
	}
	one, err := json.Marshal(map[string][]byte{partGuest: raw})
	must(t, err)
	reject("wireguard.json", append(bytes.Clone(one), '\n'))
	reject("wireguard.json", bytes.Join([][]byte{one[:len(one)-1], one[1:]}, []byte(",")))
}

func TestJoinKeysRejectsMixedOrUnknownParts(t *testing.T) {
	parts, err := splitKeys(map[string][]byte{
		"talos-secrets.yaml": []byte(partExport), "ssh": []byte("key"), "ssh.pub": []byte("pub"),
		"authority.json": []byte("{}"), "sops.agekey": []byte("synthetic"),
	})
	must(t, err)
	defer clearKeyParts(parts)
	reject := func(in map[string][]byte) {
		t.Helper()
		if files, err := joinKeys(in); files != nil || err != errFiles {
			t.Fatal("invalid parts produced a partial result or unsafe error")
		}
	}
	reject(nil)
	for name, raw := range map[string][]byte{
		"recovery": {1}, "../sops": {1}, "wireguard-unknown": make([]byte, 32),
		"ssh": {1}, "sops": {}, "flux": parts["machine"],
		"talos-ca": parts["etcd-ca"], "trustd-token": nil, "talos-client": make([]byte, MaxFile+1),
		"publisher": []byte(`{"git-writer":"YQ==","git-writer":"Yg=="}`),
		"trust":     []byte(`{"../../secret":"YQ=="}`),
	} {
		bad := maps.Clone(parts)
		bad[name] = raw
		reject(bad)
	}
	for _, name := range []string{"cluster-id", "secretbox-encryption-secret", "talos-ca", "kubernetes-service-account"} {
		bad := maps.Clone(parts)
		delete(bad, name)
		reject(bad)
	}
	got, err := joinKeys(parts)
	must(t, err)
	clearKeyParts(got)
}

func TestPartsNativeTalos(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local talosctl")
	}
	bin, err := exec.LookPath("talosctl")
	if err != nil {
		t.Skip("requires local talosctl")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "gen", "secrets", "--talos-version", "v1.14.8", "--output-file", "-")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + cmd.Dir, "XDG_CONFIG_HOME=" + cmd.Dir, "PATH=/usr/bin:/bin", "LC_ALL=C"}
	raw, err := cmd.Output()
	defer clear(raw)
	if err != nil {
		t.Fatal("local synthetic Talos export failed")
	}
	parts, err := splitKeys(map[string][]byte{"talos-secrets.yaml": raw})
	must(t, err)
	defer clearKeyParts(parts)
	files, err := joinKeys(parts)
	must(t, err)
	defer clearKeyParts(files)
	if len(parts) != 10 || len(files) != 1 || !bytes.Equal(raw, files["talos-secrets.yaml"]) {
		t.Fatal("native export did not survive a byte-exact split")
	}
}
