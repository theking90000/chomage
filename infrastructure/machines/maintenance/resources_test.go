package maintenance

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRejectedEvidenceNeverDispatches(t *testing.T) {
	c, pin := request(t)
	for _, tc := range []struct {
		name, kind, old, new string
		want                 error
	}{
		{"version", "version", "v1.14.8", "v1.14.7", ErrIdentity},
		{"architecture", "version", "amd64", "arm64", ErrIdentity},
		{"platform", "version", "metal", "cloud", ErrIdentity},
		{"os", "version", "linux", "other", ErrIdentity},
		{"server-error", "version", `"version":`, `"metadata":{"error":"UNPRINTABLE"},"version":`, ErrObservation},
		{"running", status, "maintenance", "running", ErrUnsafe},
		{"installing", status, "maintenance", "installing", ErrUnsafe},
		{"not-ready", status, `"ready":true`, `"ready":false`, ErrUnsafe},
		{"unmet", status, `"unmetConditions":[]`, `"unmetConditions":["UNPRINTABLE"]`, ErrUnsafe},
		{"foreign-node", status, address, "192.0.2.11", ErrObservation},
		{"wrong-kind", status, status, systemInfo, ErrObservation},
		{"wrong-namespace", status, `"namespace":"runtime"`, `"namespace":"network"`, ErrObservation},
		{"tearing-down", status, `"phase":"running"`, `"phase":"tearingDown"`, ErrObservation},
		{"boot-id", bootIDs, bootID, "UNPRINTABLE", ErrObservation},
		{"missing-id", systemInfo, `"uuid":`, `"absent":`, ErrObservation},
		{"wrong-id", systemInfo, strings.ToUpper(uuid), bootID, ErrIdentity},
		{"wrong-listener", service, ":50000", ":50001", ErrUnsafe},
		{"wrong-address", service, `["192.0.2.10"]`, `["192.0.2.11"]`, ErrUnsafe},
		{"proxy", service, `"listenAddress":`, `"sideroLinkInterface":"siderolink","listenAddress":`, ErrUnsafe},
		{"link-name", links, "ens3", "ens4", ErrIdentity},
		{"mac", links, "02:00:00:00:00:10", "02:00:00:00:00:11", ErrIdentity},
		{"link-down", links, "LOWER_UP", "DORMANT", ErrIdentity},
		{"link-state", links, `"operationalState":"up"`, `"operationalState":"down"`, ErrIdentity},
		{"trusted-link", links, `"id":"lo"`, `"id":"kubespan"`, ErrUnsafe},
		{"missing-ip", addresses, `"address":"192.0.2.10/32"`, `"address":"192.0.2.11/32"`, ErrIdentity},
		{"wrong-link", addresses, `"linkName":"ens3"`, `"linkName":"ens4"`, ErrIdentity},
		{"wrong-index", addresses, `"linkIndex":2`, `"linkIndex":3`, ErrIdentity},
		{"tentative", addresses, "permanent", "tentative", ErrUnsafe},
		{"no-default", routes, `"dst":""`, `"dst":"192.0.2.0/24"`, ErrObservation},
		{"gateway", routes, `"gateway":"192.0.2.1"`, `"gateway":"127.0.0.1"`, ErrUnsafe},
		{"foreign-route", routes, "ens3", "ens4", ErrUnsafe},
		{"multipath", routes, `"table":`, `"nextHops":[{}],"table":`, ErrUnsafe},
		{"chain-priority", chains, "NfTablesChainPriority(-140)", "filter", ErrUnsafe},
		{"accept-all", chains, `"policy":"drop"`, `"policy":"accept"`, ErrUnsafe},
		{"hook", chains, `"hook":"input"`, `"hook":"output"`, ErrUnsafe},
		{"inverted", chains, `"includeSubnets":`, `"invert":true,"includeSubnets":`, ErrUnsafe},
		{"public-access", chains, admin, "0.0.0.0/0", ErrUnsafe},
		{"foreign-admin", chains, admin, "198.51.100.41/32", ErrUnsafe},
		{"extra-source", chains, admin, admin + `","0.0.0.0/0`, ErrUnsafe},
		{"unknown-accept", chains, `"rules":[`, `"rules":[{"verdict":"accept"},`, ErrUnsafe},
		{"trusted-uplink", chains, `"kubespan"`, `"ens3"`, ErrUnsafe},
		{"broad-ports", chains, `"hi":50000`, `"hi":50001`, ErrUnsafe},
		{"udp", chains, `"protocol":"tcp"`, `"protocol":"udp"`, ErrUnsafe},
		{"stale-discovery", ready, `"ready":true`, `"ready":false`, ErrUnsafe},
		{"size", disks, "42949672960", "42949672448", ErrIdentity},
		{"unknown-size", disks, "42949672960", "null", ErrObservation},
		{"fractional-size", disks, "42949672960", "42949672960.0", ErrObservation},
		{"wrong-path", disks, "/dev/vda", "/dev/vdb", ErrObservation},
		{"missing-write-state", disks, `"readonly":false,`, "", ErrUnsafe},
		{"protected-disk", disks, `"readonly":false`, `"readonly":true`, ErrUnsafe},
		{"extra-writable", disks, `"readonly":true`, `"readonly":false`, ErrUnsafe},
		{"unknown-secondary", disks, `"readonly":true,`, "", ErrUnsafe},
		{"layered-disk", disks, `"cdrom":false`, `"cdrom":false,"secondary_disks":["sda"]`, ErrUnsafe},
		{"mismatched-table", volumes, "42949672960", "42949672448", ErrObservation},
		{"unclassified", volumes, `"name":"gpt"`, `"name":""`, ErrObservation},
		{"parent", volumes, `"parent":"vda"`, `"parent":"vdb"`, ErrObservation},
		{"bad-partition-id", volumes, "cfed32c6-0580-427c-8e97-2f96d821fa74", "UNPRINTABLE", ErrObservation},
		{"misaligned", volumes, "1048576", "13", ErrObservation},
		{"overflow", volumes, "40000000000", "42949672960", ErrObservation},
		{"talosmeta", volumes, `"name":"ext4"`, `"name":"talosmeta"`, ErrUnsafe},
		{"talos-state", volumes, `"partition_index":1`, `"partition_index":1,"partition_label":"STATE"`, ErrUnsafe},
		{"talos-ephemeral", volumes, `"partition_index":1`, `"partition_index":1,"label":"EPHEMERAL"`, ErrUnsafe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t, pin)
			old := s.output[tc.kind]
			s.output[tc.kind] = strings.Replace(old, tc.old, tc.new, 1)
			if old == s.output[tc.kind] {
				t.Fatal("ineffective fixture")
			}
			err := apply(t.Context(), c, pin, []byte(private), s.factory, verify)
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), private) || s.writes != 0 {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestIncompleteInventories(t *testing.T) {
	c, pin := request(t)
	for key := range samples() {
		for _, suffix := range []string{"empty", "repeated", "truncated"} {
			if key == systemDisks && suffix != "truncated" {
				continue
			}
			t.Run(key+"-"+suffix, func(t *testing.T) {
				s := fixture(t, pin)
				switch suffix {
				case "empty":
					s.output[key] = ""
				case "repeated":
					s.output[key] += s.output[key]
				case "truncated":
					s.output[key] += `{"node":"UNPRINTABLE"`
				}
				err := apply(t.Context(), c, pin, []byte(private), s.factory, verify)
				if err == nil || strings.Contains(err.Error(), private) || s.writes != 0 {
					t.Fatal("incomplete evidence permitted installation")
				}
			})
		}
	}
	for name, extra := range map[string]struct{ kind, record string }{
		"system-disk":               {systemDisks, record(systemDisks, "system-disk", `{"diskID":"vda","devPath":"/dev/vda"}`)},
		"foreign-discovered-volume": {volumes, record(volumes, "other", `{"dev_path":"/dev/other","partition_label":"META"}`)},
		"overlap":                   {volumes, record(volumes, "vda2", `{"dev_path":"/dev/vda2","type":"partition","parent":"vda","parent_dev_path":"/dev/vda","partition_index":2,"size":1048576,"offset":1048576,"partition_uuid":"59e927e5-2450-46c9-8682-07af5d6e0fd8"}`)},
		"other-firewall":            {chains, record(chains, "other", `{"hook":"input","policy":"accept"}`)},
	} {
		t.Run(name, func(t *testing.T) {
			s := fixture(t, pin)
			s.output[extra.kind] += extra.record
			if err := apply(t.Context(), c, pin, []byte(private), s.factory, verify); !errors.Is(err, ErrUnsafe) || s.writes != 0 {
				t.Fatal(err)
			}
		})
	}
}

func TestObservationChanges(t *testing.T) {
	c, pin := request(t)
	for _, tc := range []struct {
		kind, old, new string
		want           error
	}{
		{status, "maintenance", "installing", ErrUnsafe},
		{bootIDs, bootID, uuid, ErrIdentity},
	} {
		s := fixture(t, pin)
		s.override = func(key string, n int, out string) (string, string, error) {
			if key == tc.kind && n == 2 {
				return strings.Replace(out, tc.old, tc.new, 1), "", nil
			}
			return out, "", nil
		}
		err := apply(t.Context(), c, pin, []byte(private), s.factory, verify)
		if !errors.Is(err, tc.want) || s.writes != 0 {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := fixture(t, pin)
	s.override = func(key string, n int, out string) (string, string, error) {
		if key == bootIDs && n == 2 {
			cancel()
		}
		return out, "", nil
	}
	err := apply(ctx, c, pin, []byte(private), s.factory, verify)
	if !errors.Is(err, context.Canceled) || s.writes != 0 {
		t.Fatal("cancellation dispatched an installation")
	}
}

func TestBoundedJSON(t *testing.T) {
	for _, data := range [][]byte{
		[]byte(`{"a":1,"a":2}`), []byte(`{"x":[{"nested":true,"nested":false}]}`),
		[]byte(`{}` + "\n" + `{"spec":`), []byte(`{"number":1}` + " []"), []byte{0xff},
		[]byte(strings.Repeat("[", 40) + strings.Repeat("]", 40)), bytes.Repeat([]byte("{}"), 2049),
		bytes.Repeat([]byte(" "), outputLimit+1),
	} {
		if got, err := decode(data); err == nil || got != nil {
			t.Fatal("ambiguous response accepted")
		}
	}
	w := capture{remaining: 4}
	if n, err := w.Write([]byte("test")); err != nil || n != 4 {
		t.Fatal(err)
	}
	if n, err := w.Write([]byte("overflow")); err == nil || n != 0 || w.data.Len() != 4 {
		t.Fatal("capture limit exceeded")
	}
}
