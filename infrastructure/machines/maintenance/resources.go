package maintenance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
)

// talosctl get -o json emits a stream of objects, not a JSON array.
// Preserve exact byte counts and reject duplicate keys at every level.
type object = map[string]any

func decode(data []byte) ([]object, error) {
	if len(data) > outputLimit || !utf8.Valid(data) {
		return nil, ErrObservation
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var out []object
	for {
		v, err := value(d, 0)
		if err == io.EOF {
			return out, nil
		}
		o, ok := v.(object)
		if err != nil || !ok || len(out) >= 2048 {
			return nil, ErrObservation
		}
		out = append(out, o)
	}
}

func value(d *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, ErrObservation
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	var result any
	switch token {
	case json.Delim('{'):
		m := object{}
		for d.More() {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok {
				return nil, ErrObservation
			}
			if _, exists := m[key]; exists {
				return nil, ErrObservation
			}
			v, err := value(d, depth+1)
			if err != nil {
				return nil, ErrObservation
			}
			m[key] = v
		}
		result = m
	case json.Delim('['):
		var a []any
		for d.More() {
			v, err := value(d, depth+1)
			if err != nil {
				return nil, ErrObservation
			}
			a = append(a, v)
		}
		result = a
	default:
		return token, nil
	}
	if _, err := d.Token(); err != nil {
		return nil, ErrObservation
	}
	return result, nil
}

func text(m object, k string) string { s, _ := m[k].(string); return s }
func number(m object, k string) int64 {
	n, ok := m[k].(json.Number)
	if !ok {
		return -1
	}
	i, err := n.Int64()
	if err != nil {
		return -1
	}
	return i
}

const (
	status      = "MachineStatuses.runtime.talos.dev"
	bootIDs     = "BootIDs.runtime.talos.dev"
	systemInfo  = "SystemInformations.hardware.talos.dev"
	service     = "MaintenanceServiceConfigs.runtime.talos.dev"
	links       = "LinkStatuses.net.talos.dev"
	addresses   = "AddressStatuses.net.talos.dev"
	routes      = "RouteStatuses.net.talos.dev"
	chains      = "NfTablesChains.net.talos.dev"
	disks       = "Disks.block.talos.dev"
	volumes     = "DiscoveredVolumes.block.talos.dev"
	ready       = "DiscoveredVolumesStatuses.block.talos.dev"
	systemDisks = "SystemDisks.block.talos.dev"
)

func (cl client) list(ctx context.Context, kind string) (map[string]object, error) {
	namespace := "runtime"
	switch kind {
	case systemInfo:
		namespace = "hardware"
	case links, addresses, routes, chains:
		namespace = "network"
	}
	records, err := cl.read(ctx, kind, "get", kind, "--namespace", namespace, "--output", "json")
	if err != nil {
		return nil, err
	}
	items := map[string]object{}
	for _, r := range records {
		md, _ := r["metadata"].(object)
		id := text(md, "id")
		spec, _ := r["spec"].(object)
		if r["node"] != cl.target.Address || md["namespace"] != namespace || md["type"] != kind || md["phase"] != "running" ||
			id == "" || items[id] != nil || spec == nil {
			return nil, fmt.Errorf("%w, %s", ErrObservation, kind)
		}
		items[id] = spec
	}
	if len(items) == 0 && kind != systemDisks {
		return nil, fmt.Errorf("%w, empty %s", ErrObservation, kind)
	}
	return items, nil
}

func (cl client) single(ctx context.Context, kind, id string) (object, error) {
	items, err := cl.list(ctx, kind)
	if err != nil {
		return nil, err
	}
	if len(items) != 1 || items[id] == nil {
		return nil, fmt.Errorf("%w, expected one %s", ErrObservation, kind)
	}
	return items[id], nil
}

func (cl client) version(ctx context.Context) error {
	records, err := cl.read(ctx, "server version", "version", "--json")
	if err != nil {
		return err
	}
	if len(records) != 1 {
		return ErrObservation
	}
	r := records[0]
	version, _ := r["version"].(object)
	platform, _ := r["platform"].(object)
	meta, _ := r["metadata"].(object)
	features, _ := r["features"].(object)
	if meta["error"] != nil || meta["status"] != nil || version == nil || platform == nil {
		return ErrObservation
	}
	if host, ok := meta["hostname"]; ok && host != cl.target.Address {
		return fmt.Errorf("%w, Talos RPC node", ErrIdentity)
	}
	if version["tag"] != artifacts.Version || version["arch"] != cl.target.Arch || version["os"] != "linux" ||
		platform["name"] != "metal" || platform["mode"] != "metal" || features["rbac"] == true {
		return fmt.Errorf("%w, Talos release or platform", ErrIdentity)
	}
	return nil
}

// Bookend the non-atomic COSI list operations with the same boot ID and
// maintenance status. Missing permissions always stop the inspection.
func (cl client) checkpoint(ctx context.Context) (string, error) {
	s, err := cl.single(ctx, status, "machine")
	if err != nil {
		return "", err
	}
	health, _ := s["status"].(object)
	if s["stage"] != "maintenance" || health["ready"] != true {
		return "", fmt.Errorf("%w, maintenance stage or readiness", ErrUnsafe)
	}
	if raw := health["unmetConditions"]; raw != nil {
		list, ok := raw.([]any)
		if !ok || len(list) != 0 {
			return "", ErrUnsafe
		}
	}
	b, err := cl.single(ctx, bootIDs, "boot-id")
	if err != nil {
		return "", err
	}
	id := text(b, "bootID")
	if !intent.UUID(id) {
		return "", fmt.Errorf("%w, boot ID", ErrObservation)
	}
	return id, nil
}

func (cl client) observe(ctx context.Context) (Facts, error) {
	if err := cl.version(ctx); err != nil {
		return Facts{}, err
	}
	id, err := cl.checkpoint(ctx)
	if err != nil {
		return Facts{}, err
	}
	info, err := cl.single(ctx, systemInfo, "systeminformation")
	if err != nil {
		return Facts{}, err
	}
	uuid := strings.ToLower(text(info, "uuid"))
	if !intent.UUID(uuid) {
		return Facts{}, fmt.Errorf("%w, hardware UUID", ErrObservation)
	}
	if uuid != cl.target.Identity.UUID {
		return Facts{}, fmt.Errorf("%w, hardware UUID", ErrIdentity)
	}
	f := Facts{Name: cl.name, Version: artifacts.Version, Arch: cl.target.Arch, BootID: id, consoleSPKI: cl.spki}
	f.Identity.UUID = uuid
	if err := cl.network(ctx, &f); err != nil {
		return Facts{}, err
	}
	if err := cl.storage(ctx, &f); err != nil {
		return Facts{}, err
	}
	again, err := cl.checkpoint(ctx)
	if err != nil {
		return Facts{}, err
	}
	if again != id || f.Identity != cl.target.Identity {
		return Facts{}, ErrIdentity
	}
	if err := ctx.Err(); err != nil {
		return Facts{}, err
	}
	return f, nil
}
