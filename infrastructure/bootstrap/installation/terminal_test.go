package installation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

func TestHostPinFirstUse(t *testing.T) {
	candidate := debian.Target{Address: "192.0.2.10", User: "debian", Port: 2222}
	line := hostKey(t)
	probe := offeredHost(t, candidate.Address, candidate.Port, line)
	pin, err := probe(t.Context(), candidate.Address, candidate.Port)
	must(t, err)
	for _, answer := range []string{"y", "Yes", "", "N"} {
		var output strings.Builder
		ui := answers(answer)
		ui.out = &output
		approved := answer == "y" || answer == "Yes"
		calls := 0
		got, err := ui.verifyCandidate(t.Context(), probe, func(_ context.Context, address string, port uint16, raw string) (string, error) {
			calls++
			if !approved || address != candidate.Address || port != candidate.Port || raw != pin {
				t.Fatal("unexpected SSH verification")
			}
			return line, nil
		}, candidate)
		text := output.String()
		if !strings.Contains(text, "192.0.2.10:2222") || !strings.Contains(text, pin) || !strings.Contains(text, "[y/N]") || strings.Contains(text, line) {
			t.Fatal("missing or unsafe first-use prompt")
		}
		if approved {
			if err != nil || got.HostKey != line || calls != 1 {
				t.Fatal("first-use confirmation failed", err)
			}
		} else if !errors.Is(err, errCancelled) || got != (debian.Target{}) || calls != 0 {
			t.Fatal("implicit trust")
		}
	}
}

func TestHostPinRejectsChangedCandidate(t *testing.T) {
	candidate := debian.Target{Address: "192.0.2.10", User: "root"}
	probe := offeredHost(t, candidate.Address, 22, hostKey(t))
	changed := hostKey(t)
	pin, err := offeredHost(t, candidate.Address, 22, changed)(t.Context(), candidate.Address, 22)
	must(t, err)
	ui := answers(pin, "next")
	got, err := ui.verifyCandidate(t.Context(), probe, func(context.Context, string, uint16, string) (string, error) {
		return changed, nil // The pasted pin matches only the new server.
	}, candidate)
	if next, _ := ui.line(t.Context()); !errors.Is(err, debian.ErrIdentity) || got != (debian.Target{}) || next != "next" {
		t.Fatal("accepted replacement or asked again", err)
	}
	fail := func(context.Context, string, uint16) (string, error) { return "", debian.ErrUnreachable }
	ui = answers("y")
	got, err = ui.verifyCandidate(t.Context(), fail, nil, candidate)
	if next, _ := ui.line(t.Context()); !errors.Is(err, debian.ErrUnreachable) || got != (debian.Target{}) || next != "y" {
		t.Fatal("asked for trust after a failed probe", err)
	}
}

func TestEnrollmentRepeatsOnlyMalformedHostPin(t *testing.T) {
	const pin = "256 SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA root@guest (ED25519)"
	var output strings.Builder
	ui := answers("beacon", "192.0.2.10:2222", "root", "UNPRINTABLE", "bad again", pin, "next")
	ui.out = &output
	key := hostKey(t)
	calls := 0
	verify := func(ctx context.Context, address string, port uint16, raw string) (string, error) {
		calls++
		if address != "192.0.2.10" || port != 2222 {
			t.Fatal("retry changed the pinned host")
		}
		if raw == pin {
			return key, nil
		}
		return "", debian.ErrHostFingerprint
	}
	name, target, err := ui.machine(t.Context(), true)
	must(t, err)
	target, err = ui.verifyCandidate(t.Context(), offeredHost(t, "192.0.2.10", 2222, key), verify, target)
	if err != nil || name != "beacon" || target.HostKey != key || target.User != "root" || calls != 3 {
		t.Fatal("fingerprint correction failed", err)
	}
	text := output.String()
	if strings.Contains(text, "UNPRINTABLE") || strings.Contains(text, pin) ||
		strings.Count(text, "First control plane") != 1 || strings.Count(text, "IPv4 address") != 1 ||
		strings.Count(text, "Account with") != 1 || strings.Count(text, "ssh-keygen -lf") != 1 ||
		strings.Count(text, "256 SHA256:<digest> root@host (ED25519)") != 2 || strings.Count(text, "[y/N]") != 3 {
		t.Fatal("unclear prompt, repeated enrollment questions or echoed input")
	}
	if next, _ := ui.line(t.Context()); next != "next" {
		t.Fatal("consumed input after a match")
	}
}

func TestHostPinStopsOnVerificationFailure(t *testing.T) {
	candidate := debian.Target{Address: "192.0.2.10", User: "debian"}
	probe := offeredHost(t, candidate.Address, 22, hostKey(t))
	for _, failure := range []error{debian.ErrIdentity, debian.ErrUnreachable, debian.ErrInvalidTarget, debian.ErrIncomplete, context.Canceled} {
		ui := answers("first", "next")
		calls := 0
		target, err := ui.verifyCandidate(t.Context(), probe, func(context.Context, string, uint16, string) (string, error) {
			calls++
			return "unverified", failure
		}, candidate)
		if target != (debian.Target{}) || !errors.Is(err, failure) || calls != 1 {
			t.Fatal("verification failure retried or returned unverified key", failure)
		}
		if next, _ := ui.line(t.Context()); next != "next" {
			t.Fatal("read another fingerprint after verification failure")
		}
	}
}

func TestHostPinStopsOnBlankOrCancellation(t *testing.T) {
	candidate := debian.Target{Address: "192.0.2.10", User: "root"}
	probe := offeredHost(t, candidate.Address, 22, hostKey(t))
	for _, blank := range []string{"", "  ", "n", "No", "stop"} {
		ui := answers("bad", blank)
		calls := 0
		target, err := ui.verifyCandidate(t.Context(), probe, func(context.Context, string, uint16, string) (string, error) {
			calls++
			return "", debian.ErrHostFingerprint
		}, candidate)
		if target != (debian.Target{}) || !errors.Is(err, errCancelled) || calls != 1 {
			t.Fatal("blank input did not cancel before verification", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ui := answers("bad", "next")
	_, err := ui.verifyCandidate(ctx, probe, func(context.Context, string, uint16, string) (string, error) {
		cancel()
		return "", debian.ErrHostFingerprint
	}, candidate)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
