package commission

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func currentReservation(ctx context.Context) error { return ctx.Err() }

func TestProofRequiresCurrentReservation(t *testing.T) {
	s, f := fixture(t, false)
	p, err := s.check()
	must(t, err)
	if err := s.bootstrap(p, nil); !errors.Is(err, ErrProof) || f.dispatch.Load() != 0 {
		t.Fatal("missing reservation accepted", err)
	}
	before := f.reads.Load()
	stale := errors.New("stale revision")
	err = s.bootstrap(p, func(context.Context) error {
		if f.reads.Load() <= before || f.dispatch.Load() != 0 {
			t.Fatal("check was outside the dispatch boundary")
		}
		return stale
	})
	if !errors.Is(err, stale) || f.dispatch.Load() != 0 || p.valid() {
		t.Fatal("lost or reused a denied reservation", err)
	}
	if !errors.Is(s.bootstrap(p, currentReservation), ErrProof) || f.dispatch.Load() != 0 {
		t.Fatal("denied proof reused")
	}
}

func TestConsentAndSingleDispatch(t *testing.T) {
	s, f := fixture(t, false)
	p, err := s.check()
	if err != nil || p.BootID() != bootID || f.dispatch.Load() != 0 {
		t.Fatal("preflight", err)
	}
	initial := f.reads.Load()
	if err = s.recheck(p); err != nil || f.dispatch.Load() != 0 || f.reads.Load() != 2*initial {
		t.Fatal("read-only recheck", err)
	}
	cp := *p
	if err = s.bootstrap(p, currentReservation); err != nil || f.dispatch.Load() != 1 || f.reads.Load() != 3*initial {
		t.Fatal("fresh recheck before dispatch", err)
	}
	if !errors.Is(s.bootstrap(&cp, currentReservation), ErrProof) || !errors.Is(s.recheck(p), ErrProof) || f.dispatch.Load() != 1 {
		t.Fatal("proof was reused")
	}
	if _, err := s.ready(); !errors.Is(err, ErrPending) || f.dispatch.Load() != 1 {
		t.Fatal("fresh machine already ready", err)
	}
	ready, done := fixture(t, true)
	if uid, err := ready.ready(); err != nil || uid != namespaceID || done.dispatch.Load() != 0 {
		t.Fatal("readiness", err)
	}
	if p, err := ready.check(); p != nil || !errors.Is(err, ErrUnsafe) || done.dispatch.Load() != 0 {
		t.Fatal("formed cluster allowed bootstrap", err)
	}
}

func TestConcurrentCopiesCannotRepeat(t *testing.T) {
	s, f := fixture(t, false)
	p, err := s.check()
	if err != nil {
		t.Fatal(err)
	}
	var success atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		cp := *p
		wg.Go(func() {
			err := s.bootstrap(&cp, currentReservation)
			if err == nil {
				success.Add(1)
			} else if !errors.Is(err, ErrProof) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if success.Load() != 1 || f.dispatch.Load() != 1 {
		t.Fatal("concurrent dispatch")
	}
}

func TestUnconfirmedDispatch(t *testing.T) {
	for _, test := range []string{"lost", "partial", "cancel"} {
		t.Run(test, func(t *testing.T) {
			s, f := fixture(t, false)
			p, err := s.check()
			if err != nil {
				t.Fatal(err)
			}
			switch test {
			case "lost":
				delete(f.talos, "bootstrap")
			case "partial":
				f.talos["bootstrap"] = "SECRET"
			case "cancel":
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				s.ctx = ctx
				original := s.talos
				s.talos = func(args ...string) ([]byte, error) {
					if args[0] == "bootstrap" {
						cancel()
					}
					return original(args...)
				}
			}
			err = s.bootstrap(p, currentReservation)
			if !errors.Is(err, ErrAmbiguous) || errors.Is(err, ErrPending) || strings.Contains(err.Error(), "SECRET") {
				t.Fatal("incorrect ambiguous failure", err)
			}
			if !errors.Is(s.bootstrap(p, currentReservation), ErrProof) || f.dispatch.Load() != 1 {
				t.Fatal("uncertain RPC repeated")
			}
		})
	}
}

func TestRejectMismatchedConsent(t *testing.T) {
	for _, test := range []string{"boot", "intent", "talos", "kube", "canceled", "dirty", "service", "missing", "invalid", "reboot"} {
		t.Run(test, func(t *testing.T) {
			s, f := fixture(t, false)
			p, err := s.check()
			if err != nil {
				t.Fatal(err)
			}
			switch test {
			case "missing":
				p = nil
			case "invalid":
				p = &Proof{}
			case "boot":
				f.talos[boots] = strings.ReplaceAll(f.talos[boots], bootID, namespaceID)
			case "intent":
				s.binding.intent[0]++
			case "talos":
				s.binding.talos[0]++
			case "kube":
				s.binding.kube[0]++
			case "canceled":
				var cancel context.CancelFunc
				s.ctx, cancel = context.WithCancel(t.Context())
				cancel()
			case "dirty":
				f.talos[etcdDir] += "member\n"
			case "service":
				f.talos[etcdStatus] = strings.ReplaceAll(f.talos[etcdStatus], "Preparing", "Running")
			case "reboot":
				old := s.talos
				seen := false
				s.talos = func(args ...string) ([]byte, error) {
					b, err := old(args...)
					if len(args) > 1 && args[1] == boots {
						if seen {
							return []byte(strings.ReplaceAll(string(b), bootID, namespaceID)), nil
						}
						seen = true
					}
					return b, err
				}
			}
			if err = s.bootstrap(p, currentReservation); err == nil || errors.Is(err, ErrAmbiguous) || f.dispatch.Load() != 0 {
				t.Fatal("unsafe consent", err)
			}
		})
	}
}

func TestPendingCheckpointIsolation(t *testing.T) {
	c := inventory(t)
	_, hash, err := target(c, intent.Installing)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := fixture(t, false)
	p, err := s.check()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := Ready(ctx, c, ""); !errors.Is(err, ErrRequest) || !errors.Is(Bootstrap(ctx, c, "", p, currentReservation), ErrRequest) || !errors.Is(p.Recheck(ctx, c, ""), ErrRequest) {
		t.Fatal("installing authorized an action")
	}
	c.Cluster.Trust.Pending = intent.StartingEtcd
	if _, hash2, err := target(c, intent.StartingEtcd); err != nil || hash2 != hash {
		t.Fatal("legitimate checkpoint changed binding")
	}
	if got, err := Check(ctx, c, ""); got != nil || !errors.Is(err, ErrRequest) {
		t.Fatal("minted a replacement proof")
	}
	if !errors.Is(Bootstrap(ctx, c, "", nil, currentReservation), ErrProof) || !errors.Is((*Proof)(nil).Recheck(ctx, c, ""), ErrProof) || (*Proof)(nil).BootID() != "" {
		t.Fatal("uninitialized proof accepted")
	}
	c.GitOps.Repository = "ssh://git@git.example.org/group/different.git"
	if _, hash2, err := target(c, intent.StartingEtcd); err != nil || hash2 == hash {
		t.Fatal("repository ignored")
	}
	c.Cluster.Kubernetes = "v1.37.2"
	if _, err := Ready(ctx, c, ""); !errors.Is(err, ErrRequest) {
		t.Fatal("other release accepted")
	}
}
