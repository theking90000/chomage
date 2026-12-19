package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errRelayPolicy = errors.New("expected a private, multi-relay wg-quick export for this outbound peer")
var errRelayDrift = errors.New("WireGuard identity or routes differ from the export, check the interface before restarting the watcher")

// Read just the public projection. Do not pass the config to wg or a shell.
func readRelayPolicy(path string) (profile.RelayPolicy, error) {
	var p profile.RelayPolicy
	f, err := os.Open(path)
	if err != nil {
		return p, errRelayPolicy
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return p, errRelayPolicy
	}
	line, err := bufio.NewReader(io.LimitReader(f, intent.MaxDocument)).ReadBytes('\n')
	data, ok := bytes.CutPrefix(line, []byte(profile.RelayComment))
	if err != nil || !ok || json.Unmarshal(data, &p) != nil || !intent.TunnelKey(p.PublicKey) ||
		p.Members[p.Local].Address != p.Local || p.Members[p.Local].Endpoint != "" {
		return p, errRelayPolicy
	}
	seen := map[string]bool{p.PublicKey: true}
	for ip, m := range p.Members {
		addr, err := netip.ParseAddr(ip)
		if err != nil || !addr.Is4() || !addr.IsPrivate() || ip != m.Address || m.Relay && m.Endpoint == "" {
			return p, errRelayPolicy
		}
		for _, route := range m.Routes {
			prefix, err := netip.ParsePrefix(route)
			if err != nil || !intent.RoutedPrefix(prefix) || prefix.String() != route {
				return p, errRelayPolicy
			}
		}
		if m.Endpoint != "" {
			if !intent.TunnelKey(m.Key) || seen[m.Key] {
				return p, errRelayPolicy
			}
			seen[m.Key] = true
		}
	}
	if len(p.Members.Relays()) < 2 || len(seen) >= len(p.Members) {
		return p, errRelayPolicy
	}
	return p, nil
}

func wg(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/wg", args...).Output()
	if err != nil {
		return "", errors.New("cannot access WireGuard, check wireguard-tools and interface permissions")
	}
	return strings.TrimSpace(string(out)), nil
}

// Only accept complete states produced by the same planner as wg-quick.
// A direct route or key change is never repaired by a failover.
func activeRelay(ctx context.Context, dev string, p profile.RelayPolicy) (string, error) {
	local, err := wg(ctx, "show", dev, "public-key")
	if err != nil {
		return "", err
	}
	if local != p.PublicKey {
		return "", errRelayDrift
	}
	raw, err := wg(ctx, "show", dev, "allowed-ips")
	if err != nil {
		return "", err
	}
	current := map[string]string{}
	for line := range strings.SplitSeq(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || current[fields[0]] != "" {
			return "", errRelayDrift
		}
		slices.Sort(fields[1:])
		current[fields[0]] = strings.Join(fields[1:], ",")
	}
	for _, relay := range p.Members.Relays() {
		links, err := p.Members.LinksVia(p.Local, relay)
		if err != nil {
			return "", errRelayPolicy
		}
		want := map[string]string{}
		for _, link := range links {
			want[link.Peer.Key] = strings.Join(link.AllowedIPs, ",")
		}
		if maps.Equal(current, want) {
			return relay, nil
		}
	}
	return "", errRelayDrift
}

func pingPeer(ctx context.Context, dev, ip string) (bool, error) {
	err := exec.CommandContext(ctx, "/usr/bin/ping", "-4", "-n", "-c", "2", "-W", "2", "-I", dev, ip).Run()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, errors.New("cannot probe WireGuard peers, check ping and interface permissions")
}

func relayHandshake(ctx context.Context, dev, key string) (bool, error) {
	raw, err := wg(ctx, "show", dev, "latest-handshakes")
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == key {
			ts, err := strconv.ParseInt(fields[1], 10, 64)
			if err == nil {
				age := time.Since(time.Unix(ts, 0))
				return age >= 0 && age <= 3*time.Minute, nil
			}
		}
	}
	return false, errRelayDrift
}

func externalTrial(ctx context.Context, dev string, p profile.RelayPolicy, active string) (string, bool, error) {
	ok, err := checkDestinations(p.Members, p.Local, func(ip string) (bool, error) {
		return pingPeer(ctx, dev, ip)
	})
	if err != nil {
		return "", false, err
	}
	if ok {
		recent, err := relayHandshake(ctx, dev, p.Members[active].Key)
		if err != nil || !recent {
			return "", false, errors.New("cannot confirm the active WireGuard handshake")
		}
	}
	selected, err := networking.RelayTrial(p.Members.Relays(), active, ok, time.Now(), func(ip string) (bool, error) {
		up, err := pingPeer(ctx, dev, ip)
		if err != nil || !up {
			return false, err
		}
		return relayHandshake(ctx, dev, p.Members[ip].Key)
	})
	return selected, ok, err
}

func watchWireGuard(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 || !intent.Name(args[0]) || len(args[0]) > 15 {
		return errors.New("use chomage watch wireguard <interface> <export-file>")
	}
	dev, path := args[0], args[1]
	p, err := readRelayPolicy(path)
	if err != nil {
		return err
	}
	var last string
	for ctx.Err() == nil {
		active, err := activeRelay(ctx, dev, p)
		if err != nil {
			return err
		}
		next, verified, probeErr := externalTrial(ctx, dev, p, active)
		if next != "" && active != next {
			if current, err := readRelayPolicy(path); err != nil || !reflect.DeepEqual(current, p) {
				return errors.New("relay policy changed, restart the watcher with the current export")
			}
			if now, err := activeRelay(ctx, dev, p); err != nil || now != active {
				return errRelayDrift
			}
			links, err := p.Members.LinksVia(p.Local, next)
			if err != nil {
				return errRelayPolicy
			}
			// WireGuard transfers exact prefixes to their new owner. Leave
			// all direct routes, endpoints, keys and keepalives intact.
			for _, link := range links {
				if link.Peer.Address == next {
					_, err = wg(ctx, "set", dev, "peer", link.Peer.Key, "allowed-ips", strings.Join(link.AllowedIPs, ","))
					break
				}
			}
			if got, check := activeRelay(ctx, dev, p); check != nil || got != next {
				return errors.Join(errors.New("relay change unconfirmed, check WireGuard routes"), err, check)
			}
		}
		status := "indirect connectivity unavailable"
		switch {
		case probeErr != nil:
			status = "indirect connectivity unknown, " + probeErr.Error()
		case verified:
			status = "verified bidirectional traffic through " + active
		case next != "" && active != next:
			status += ", trying " + next + " pending traffic checks"
		}
		if last != status {
			fmt.Fprintln(out, dev, status)
			last = status
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
	}
	return nil
}
