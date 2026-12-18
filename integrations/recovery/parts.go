package recovery

import (
	"bytes"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Each part belongs to one identity. Single-file credentials use their
// original bytes. Related files use a compact JSON byte map so the public
// half cannot be reassigned to a different role or unpacked to another path.
var keyFiles = map[string][]string{
	"machine":           {"ssh", "ssh.pub"},
	"flux":              {"flux", "flux.pub"},
	"publisher":         {"git-writer", "git-writer.pub"},
	"dashboard":         {"dashboard-writer", "dashboard-writer.pub"},
	"trust":             {"authority.json", "known_hosts", "ssh_known_hosts"},
	"sops":              {"sops.agekey"},
	"talos-client":      {"talosconfig"},
	"kubernetes-client": {"kubeconfig"},
}

// The v1.14.8 export is an ordered, single-line scalar format. Keep each
// original byte range together, including its section header if first in
// the section. A CA's certificate and key always occupy the same part.
var talosFields = [...]struct {
	name, section, field string
	signer               bool
}{
	{"cluster-id", "cluster", "id", false},
	{"cluster-secret", "", "secret", false},
	{"bootstrap-token", "secrets", "bootstraptoken", false},
	{"secretbox-encryption-secret", "", "secretboxencryptionsecret", false},
	{"aescbc-encryption-secret", "", "aescbcencryptionsecret", false},
	{"trustd-token", "trustdinfo", "token", false},
	{"etcd-ca", "certs", "etcd", true},
	{"kubernetes-ca", "", "k8s", true},
	{"kubernetes-aggregator-ca", "", "k8saggregator", true},
	{"kubernetes-service-account", "", "k8sserviceaccount", true},
	{"talos-ca", "", "os", true},
}

var (
	exportScalar = regexp.MustCompile(`^[a-zA-Z0-9+./_=-]+$`)
	wireUUID     = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func clearKeyParts(parts map[string][]byte) {
	for _, b := range parts {
		clear(b)
	}
}

// splitKeys does not modify or retain input slices. The caller must clear
// every returned part. Profile validation still owns cryptographic checks.
func splitKeys(files map[string][]byte) (map[string][]byte, error) {
	if !validFiles(files) {
		return nil, errFiles
	}
	parts := make(map[string][]byte)
	remaining := len(files)
	for name, names := range keyFiles {
		if len(names) == 1 {
			if data := files[names[0]]; data != nil {
				parts[name] = bytes.Clone(data)
				remaining--
			}
			continue
		}
		group := make(map[string][]byte)
		for _, file := range names {
			if value := files[file]; value != nil {
				group[file] = value
			}
		}
		if len(group) > 0 {
			raw, err := json.Marshal(group)
			if err != nil {
				clearKeyParts(parts)
				return nil, errFiles
			}
			parts[name] = raw
			remaining -= len(group)
		}
	}
	if data := files["talos-secrets.yaml"]; data != nil {
		if !splitTalos(data, parts) {
			clearKeyParts(parts)
			return nil, errFiles
		}
		remaining--
	}
	if data := files["wireguard.json"]; data != nil {
		if !splitWireGuard(data, parts) {
			clearKeyParts(parts)
			return nil, errFiles
		}
		remaining--
	}
	if remaining != 0 { // Never silently drop a future Allowed file.
		clearKeyParts(parts)
		return nil, errFiles
	}
	return parts, nil
}

// Match only the native block layout and the two-space equivalent. More
// permissive YAML (anchors, comments, multiple documents, flow style) could
// move a second identity's bytes or references into an unrelated part.
func splitTalos(raw []byte, parts map[string][]byte) bool {
	indent := 0
	read := func(depth int, key string, scalar bool) bool {
		line, rest, newline := bytes.Cut(raw, []byte{'\n'})
		if newline {
			line = bytes.TrimSuffix(line, []byte{'\r'})
		}
		left, value, ok := bytes.Cut(line, []byte{':'})
		field := bytes.TrimLeft(left, " ")
		spaces := len(left) - len(field)
		if depth == 1 && indent == 0 {
			if spaces != 2 && spaces != 4 {
				return false
			}
			indent = spaces
		}
		if !ok || spaces != depth*indent || !bytes.Equal(field, []byte(key)) {
			return false
		}
		raw = rest
		if scalar {
			return len(value) > 1 && value[0] == ' ' && exportScalar.Match(value[1:])
		}
		return len(value) == 0
	}
	encryption := 0
	for _, part := range talosFields {
		start := raw
		if part.section != "" && !read(0, part.section, false) {
			return false
		}
		if part.field == "secretboxencryptionsecret" || part.field == "aescbcencryptionsecret" {
			if !bytes.HasPrefix(bytes.TrimLeft(raw, " "), []byte(part.field+":")) {
				continue
			}
			encryption++
		}
		if !read(1, part.field, !part.signer) {
			return false
		}
		if part.signer {
			if part.field != "k8sserviceaccount" && !read(2, "crt", true) {
				return false
			}
			if !read(2, "key", true) {
				return false
			}
		}
		parts[part.name] = bytes.Clone(start[:len(start)-len(raw)])
	}
	return len(raw) == 0 && encryption == 1
}

func wireIdentity(id string) bool {
	return id == "operator" || wireUUID.MatchString(id) &&
		id != "00000000-0000-0000-0000-000000000000" && id != "ffffffff-ffff-ffff-ffff-ffffffffffff"
}

func splitWireGuard(raw []byte, parts map[string][]byte) bool {
	var keys map[string][]byte
	// At most 256 UUIDs and the portable operator. Each encoded entry is
	// shorter than 90 bytes, with no escaping or whitespace.
	if len(raw) > 257*90 || json.Unmarshal(raw, &keys) != nil {
		clearKeyParts(keys)
		return false
	}
	defer clearKeyParts(keys)
	canonical, err := json.Marshal(keys)
	defer clear(canonical)
	if err != nil || !bytes.Equal(raw, canonical) {
		return false
	}
	machines := 0
	for id, key := range keys {
		if !wireIdentity(id) || len(key) != 32 || bytes.Equal(key, make([]byte, 32)) {
			return false
		}
		if id != "operator" {
			machines++
		}
		parts["wireguard-"+id] = bytes.Clone(key)
	}
	return machines > 0 && machines <= 256
}

// joinKeys accepts only a canonical partition of the approved files. This
// final comparison rejects unknown parts, duplicate JSON members, misplaced
// YAML fragments and extra bytes without interpreting names as paths.
func joinKeys(parts map[string][]byte) (map[string][]byte, error) {
	if len(parts) == 0 || len(parts) > len(keyFiles)+len(talosFields)+257 {
		return nil, errFiles
	}
	left := maxPlaintext
	for name, raw := range parts {
		if !instanceName.MatchString(name) || name == "recovery" || len(raw) == 0 || len(raw) > left {
			return nil, errFiles
		}
		left -= len(raw)
	}
	files := make(map[string][]byte)
	if !collectKeys(parts, files) {
		clearKeyParts(files)
		return nil, errFiles
	}
	check, err := splitKeys(files)
	defer clearKeyParts(check)
	if err != nil || !maps.EqualFunc(parts, check, bytes.Equal) {
		clearKeyParts(files)
		return nil, errFiles
	}
	return files, nil
}

func collectKeys(parts, files map[string][]byte) bool {
	for role, names := range keyFiles {
		data := parts[role]
		if data == nil {
			continue
		}
		if len(names) == 1 {
			files[names[0]] = bytes.Clone(data)
			continue
		}
		var group map[string][]byte
		if bytes.Count(data, []byte{':'}) > len(names) || json.Unmarshal(data, &group) != nil {
			clearKeyParts(group)
			return false
		}
		for file := range group {
			if !slices.Contains(names, file) {
				clearKeyParts(group)
				return false
			}
		}
		maps.Copy(files, group)
	}
	var chunks [][]byte
	for _, part := range talosFields {
		if raw := parts[part.name]; raw != nil {
			chunks = append(chunks, raw)
		}
	}
	if len(chunks) > 0 {
		files["talos-secrets.yaml"] = bytes.Join(chunks, nil)
	}
	wg := map[string][]byte{}
	for name, raw := range parts {
		if id, ok := strings.CutPrefix(name, "wireguard-"); ok {
			if !wireIdentity(id) || len(raw) != 32 {
				return false
			}
			wg[id] = raw
		}
	}
	if len(wg) > 0 {
		data, err := json.Marshal(wg)
		if err != nil {
			return false
		}
		files["wireguard.json"] = data
	}
	return true
}
