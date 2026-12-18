package maintenance

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestApplyRequiresOriginalInspectionAndVerifier(t *testing.T) {
	c, pin := request(t)
	s := fixture(t, pin)
	approved := s.review(c)
	for _, invalid := range []Approval{{}, {Facts: approved.Facts}, {Verify: approved.Verify}} {
		if err := Apply(t.Context(), c, pin, []byte(private), invalid); !errors.Is(err, ErrRequest) {
			t.Fatal("incomplete approval selected the CLI", err)
		}
	}
	deny := func() (command, error) { t.Fatal("contacted another console key"); return nil, nil }
	if err := apply(t.Context(), c, syntheticPin("other"), []byte(private), deny, verify, approved); !errors.Is(err, ErrRequest) {
		t.Fatal("reused approval across pins")
	}
}

func TestChangedValidEvidenceRequiresNewApproval(t *testing.T) {
	c, pin := tunnelRequest(t, false)
	for _, tc := range []struct{ name, kind, before, after string }{
		{"new boot", bootIDs, bootID, workerID},
		{"new gateway", routes, `"192.0.2.1"`, `"192.0.2.2"`},
		{"new lease", addresses, address + "/32", address + "/24"},
		{"new MTU", links, `"mtu":1500`, `"mtu":1492`},
		{"recreated partition", volumes, "cfed32c6-0580-427c-8e97-2f96d821fa74", "cfed32c6-0580-427c-8e97-2f96d821fa75"},
		{"resized partition", volumes, "40000000000", "39999999488"},
		{"new partition", volumes, "", record(volumes, "vda2", `{"dev_path":"/dev/vda2","type":"partition","parent":"vda","parent_dev_path":"/dev/vda","partition_index":2,"partition_type":"21686148-6449-6e6f-744e-656564454649","size":1048576,"offset":42947575808,"partition_uuid":"59e927e5-2450-46c9-8682-07af5d6e0fd8"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t, pin)
			original := s.review(c)
			if tc.before == "" {
				s.output[tc.kind] += tc.after
			} else {
				s.output[tc.kind] = strings.ReplaceAll(s.output[tc.kind], tc.before, tc.after)
			}
			// A different but internally consistent observation is not
			// evidence that the earlier approval still applies.
			updated := s.review(c)
			if updated.Facts == original.Facts {
				t.Fatal("ineffective fixture")
			}
			err := apply(t.Context(), c, pin, []byte(private), s.factory, verify, original)
			if !errors.Is(err, ErrIdentity) || s.writes != 0 || s.verified != 0 || s.read[bootIDs] != 2 {
				t.Fatal("changed facts reached the reservation or dispatch", err)
			}
		})
	}
}

func TestFinalReservationStopsWorkerDispatch(t *testing.T) {
	c, pin := tunnelRequest(t, true)
	expired := errors.New("installation checkpoint changed")
	for _, tc := range []struct {
		name string
		want error
	}{
		{"stale reservation", expired}, {"cancelled during verification", context.Canceled}, {"approved", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := workerFixture(t, pin)
			a := s.review(c)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			input := []byte(private)
			check := a.Verify
			a.Verify = func(final context.Context) error {
				if err := check(final); err != nil {
					return err
				}
				// The check cannot change the bytes verified earlier.
				clear(input)
				switch tc.want {
				case expired:
					return expired
				case context.Canceled:
					cancel()
				}
				return nil
			}
			err := apply(ctx, c, pin, input, s.factory, verifyJoin, a)
			if !errors.Is(err, tc.want) || errors.Is(err, ErrApplyUnconfirmed) || s.verified != 1 ||
				(s.writes == 1) != (tc.want == nil) {
				t.Fatal("wrong verification order or dispatch count", err)
			}
		})
	}
}
