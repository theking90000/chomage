package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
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
