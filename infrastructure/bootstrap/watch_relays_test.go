package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

func TestManagedRelayTrial(t *testing.T) {
	const primary, backup, a, b = "10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4"
	tun := &intent.Tunnel{
		Peers: map[string]intent.TunnelPeer{"a": {Address: a}, "b": {Address: b}},
		Members: intent.Topology{
			primary: {Address: primary, Endpoint: "192.0.2.1:51820", Relay: true},
			backup:  {Address: backup, Endpoint: "192.0.2.2:51820", Relay: true},
			a:       {Address: a}, b: {Address: b},
		},
	}
	targets := []relayTarget{{name: "a", from: primary}, {name: "b", from: primary}}
	up := func(string) (bool, error) { return true, nil }
	unknown := errors.New("Kubernetes API unavailable")
	var writes int
	switchTo := func(hop string) error {
		writes++
		if hop != backup {
			t.Fatal("selected an unverified candidate")
		}
		return nil
	}
	now := time.Unix(60, 0)
	probe := func(src, dst string) (bool, error) {
		if src == "a" && dst == b {
			return false, nil // primary accepts direct traffic but fails to forward
		}
		if src == "b" && dst == a {
			return false, unknown // second probe lost API access
		}
		t.Fatal("probed a direct path instead of the remote peer")
		return false, nil
	}
	if status, err := runTrial(tun, targets, now, probe, up, switchTo); !errors.Is(err, unknown) || status != "" || writes != 0 {
		t.Fatal("dependency loss permitted a change", status, err)
	}
	failed := func(string, string) (bool, error) { return false, nil }
	status, err := runTrial(tun, targets, now, failed, up, switchTo)
	if err != nil || !strings.Contains(status, "unavailable") || writes != 1 {
		t.Fatal("premature recovery or no switch", status, err)
	}
	targets[0].from, targets[1].from = backup, backup
	healthy := func(string, string) (bool, error) { return true, nil }
	status, err = runTrial(tun, targets, now.Add(time.Minute), healthy, up, switchTo)
	if err != nil || !strings.Contains(status, "verified bidirectional traffic through "+backup) || writes != 1 {
		t.Fatal("recovered primary disturbed working traffic", status, err)
	}
}

func TestRelayProbeOutput(t *testing.T) {
	for _, tc := range []struct {
		report         string
		code           int
		healthy, known bool
	}{
		{"2 packets transmitted, 2 packets received, 0% packet loss", 0, true, true},
		{"2 packets transmitted, 0 packets received, 100% packet loss", 1, false, true},
		{"", 1, false, false},
		{"2 packets transmitted, 0 packets received, 100% packet loss", 0, false, false},
	} {
		ok, err := pingResult(tc.report, tc.code)
		if ok != tc.healthy || (err == nil) != tc.known {
			t.Fatal("ambiguous probe result", tc)
		}
	}
}

func TestSleepingPeerDoesNotDisplaceWorkingRelay(t *testing.T) {
	const primary, backup, laptop, a, b = "10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4", "10.0.0.5"
	tun := &intent.Tunnel{
		Peers: map[string]intent.TunnelPeer{"a": {Address: a}, "b": {Address: b}},
		Members: intent.Topology{
			primary: {Address: primary, Endpoint: "192.0.2.1:51820", Relay: true, Key: "primary"},
			backup:  {Address: backup, Endpoint: "192.0.2.2:51820", Relay: true, Key: "backup"},
			laptop:  {Address: laptop}, a: {Address: a}, b: {Address: b},
		},
	}
	for _, watcher := range []string{"managed", "external"} {
		t.Run(watcher, func(t *testing.T) {
			active := primary
			// A loses forwarding at minute 1 and recovers at minute 4.
			// The laptop sleeps until minute 7. Both relays answer directly.
			for minute := int64(0); minute <= 7; minute++ {
				now := time.Unix(minute*60, 0)
				sleeping := minute >= 1 && minute < 7
				probes := map[string]int{}
				ping := func(ip string) (bool, error) {
					probes[ip]++
					switch ip {
					case primary, backup:
						return true, nil
					case laptop:
						return !sleeping, nil
					case a, b:
						return active == backup || minute == 0 || minute >= 4, nil
					default:
						t.Fatal("unexpected probe", ip)
						return false, nil
					}
				}
				check := func(next, status string, err error) {
					t.Helper()
					if err != nil || sleeping != strings.Contains(status, laptop) {
						t.Fatal("incorrect laptop report", minute, status, err)
					}
					if minute == 1 {
						if next != backup || !strings.Contains(status, "unavailable") {
							t.Fatal("expected trial on backup", next, status)
						}
						return
					}
					if next != "" || sleeping != strings.Contains(status, "partial") || !strings.Contains(status, active) {
						t.Fatal("working path disrupted or misreported", minute, next, status)
					}
				}
				if watcher == "managed" {
					targets := []relayTarget{{name: "a", from: active}, {name: "b", from: active}}
					var next string
					status, err := runTrial(tun, targets, now, func(_, ip string) (bool, error) { return ping(ip) }, ping, func(relay string) error {
						next = relay
						return nil
					})
					check(next, status, err)
				} else {
					// Both independent watchers decide before either moves.
					for _, src := range []string{a, b} {
						policy := profile.RelayPolicy{Local: src, Members: tun.Members}
						check(externalTrial(policy, active, now, ping, func(key string) (bool, error) {
							if key != tun.Members[backup].Key && minute != 0 {
								t.Fatal("verified the wrong WireGuard peer", key)
							}
							return true, nil
						}))
					}
				}
				if probes[a] != 1 || probes[b] != 1 || probes[laptop] != 2 {
					t.Fatal("missing peer or direction", probes)
				}
				if minute == 1 {
					active = backup
				}
			}
		})
	}
}

// An interrupted change may leave two groups on different relays. Keep
// both while each is forwarding, and move only the group that loses traffic.
func TestPartialRelaySwitch(t *testing.T) {
	const primary, backup = "10.0.0.1", "10.0.0.2"
	tun := &intent.Tunnel{
		Peers: map[string]intent.TunnelPeer{},
		Members: intent.Topology{
			primary: {Address: primary, Endpoint: "192.0.2.1:51820", Relay: true},
			backup:  {Address: backup, Endpoint: "192.0.2.2:51820", Relay: true},
		},
	}
	var targets []relayTarget
	via := map[string]string{"10.0.0.3": backup, "10.0.0.4": backup, "10.0.0.5": primary, "10.0.0.6": primary}
	for ip, hop := range via {
		tun.Members[ip] = intent.NetworkMember{Address: ip}
		tun.Peers[ip] = intent.TunnelPeer{Address: ip}
		targets = append(targets, relayTarget{name: ip, from: hop})
	}
	for _, primaryUp := range []bool{true, false} {
		var next string
		status, err := runTrial(tun, targets, time.Unix(120, 0), func(src, dst string) (bool, error) {
			return via[src] == via[dst] && (via[src] == backup || primaryUp), nil
		}, func(ip string) (bool, error) { return true, nil }, func(selected string) error {
			next = selected
			return nil
		})
		if err != nil || !strings.Contains(status, "partial") || primaryUp && next != "" || !primaryUp && next != backup {
			t.Fatal("lost a working group", status, next, err)
		}
	}
}
