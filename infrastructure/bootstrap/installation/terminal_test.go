package installation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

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
	target, err = ui.verifyCandidate(t.Context(), verify, target)
	if err != nil || name != "beacon" || target.HostKey != key || target.User != "root" || calls != 3 {
		t.Fatal("fingerprint correction failed", err)
	}
	text := output.String()
	if strings.Contains(text, "UNPRINTABLE") || strings.Contains(text, pin) ||
		strings.Count(text, "First control plane") != 1 || strings.Count(text, "IPv4 address") != 1 ||
		strings.Count(text, "Account with") != 1 || strings.Count(text, "ssh-keygen -lf") != 1 ||
		strings.Count(text, "256 SHA256:<digest> root@host (ED25519)") != 2 || strings.Count(text, "Press Enter to stop") != 3 {
		t.Fatal("unclear prompt, repeated enrollment questions or echoed input")
	}
	if next, _ := ui.line(t.Context()); next != "next" {
		t.Fatal("consumed input after a match")
	}
}

func TestHostPinStopsOnVerificationFailure(t *testing.T) {
	candidate := debian.Target{Address: "192.0.2.10", User: "debian"}
	for _, failure := range []error{debian.ErrIdentity, debian.ErrUnreachable, debian.ErrInvalidTarget, debian.ErrIncomplete, context.Canceled} {
		ui := answers("first", "next")
		calls := 0
		target, err := ui.verifyCandidate(t.Context(), func(context.Context, string, uint16, string) (string, error) {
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
	for _, blank := range []string{"", "  "} {
		ui := answers("bad", blank)
		calls := 0
		target, err := ui.verifyCandidate(t.Context(), func(context.Context, string, uint16, string) (string, error) {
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
	_, err := ui.verifyCandidate(ctx, func(context.Context, string, uint16, string) (string, error) {
		cancel()
		return "", debian.ErrHostFingerprint
	}, candidate)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
