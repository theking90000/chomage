package commission

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	boots    = "BootIDs.runtime.talos.dev"
	install  = "UnattendedInstallStatuses.runtime.talos.dev"
	status   = "MachineStatuses.runtime.talos.dev"
	clocks   = "TimeStatuses.v1alpha1.talos.dev"
	roles    = "MachineTypes.config.talos.dev"
	info     = "SystemInformations.hardware.talos.dev"
	links    = "LinkStatuses.net.talos.dev"
	addrs    = "AddressStatuses.net.talos.dev"
	hosts    = "HostnameStatuses.net.talos.dev"
	system   = "SystemDisks.block.talos.dev"
	disks    = "Disks.block.talos.dev"
	volumes  = "VolumeStatuses.block.talos.dev"
	mounts   = "VolumeMountStatuses.block.talos.dev"
	specs    = "EtcdSpecs.etcd.talos.dev"
	members  = "EtcdMembers.etcd.talos.dev"
	services = "Services.v1alpha1.talos.dev"
)

func namespace(kind string) string {
	switch kind {
	case info:
		return "hardware"
	case links, addrs, hosts:
		return "network"
	case roles:
		return "config"
	case specs, members:
		return "etcd"
	default:
		return "runtime"
	}
}

// encoding/json otherwise accepts duplicate object keys (even differing
// only in case) and silently merges fields in the typed destination.
func unique(d *json.Decoder, depth int) bool {
	if depth > 48 {
		return false
	}
	t, err := d.Token()
	if err != nil {
		return false
	}
	if t != json.Delim('{') && t != json.Delim('[') {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if t == json.Delim('{') {
			raw, err := d.Token()
			k, ok := raw.(string)
			k = strings.ToLower(k)
			if err != nil || !ok || seen[k] {
				return false
			}
			seen[k] = true
		}
		if !unique(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func decode(data []byte, out any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return utf8.Valid(data) && unique(d, 0) && json.Unmarshal(data, out) == nil
}

// talosctl emits a stream of separate resource documents. Match the node,
// namespace, type, lifecycle and unique object ID on every record.
func list[T any](s *session, kind string) (map[string]T, error) {
	ns := namespace(kind)
	b, err := s.talos("get", kind, "--namespace", ns, "--output", "json")
	if err != nil {
		return nil, fmt.Errorf("%w, reading %s", err, kind)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	out := make(map[string]T)
	for {
		var raw json.RawMessage
		err = d.Decode(&raw)
		if err == io.EOF {
			return out, nil
		}
		var r struct {
			Node     string
			Metadata struct{ Namespace, Type, Phase, ID string }
			Spec     *T
		}
		if err != nil || len(out) >= 2048 || !decode(raw, &r) || r.Node != s.m.Address ||
			r.Metadata.Namespace != ns || r.Metadata.Type != kind || r.Metadata.ID == "" ||
			r.Metadata.Phase != "running" || r.Spec == nil {
			return nil, fmt.Errorf("%w, invalid %s", ErrEvidence, kind)
		}
		if _, ok := out[r.Metadata.ID]; ok {
			return nil, ErrEvidence
		}
		out[r.Metadata.ID] = *r.Spec
	}
}

func one[T any](s *session, kind, id string) (T, error) {
	var zero T
	items, err := list[T](s, kind)
	if err != nil {
		return zero, err
	}
	if len(items) == 0 {
		return zero, fmt.Errorf("%w, waiting for %s", ErrPending, kind)
	}
	v, ok := items[id]
	if !ok || len(items) != 1 {
		return zero, fmt.Errorf("%w, unexpected %s", ErrEvidence, kind)
	}
	return v, nil
}

func is(v *bool, want bool) bool { return v != nil && *v == want }
