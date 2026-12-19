// Package commission checks the first installed control plane, dispatches
// one explicitly authorized etcd bootstrap and reads back the new system UID.
// The caller owns exclusive access, durable Git checkpoints and consent.
package commission

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"sync/atomic"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
)

const kubernetes = "v1.37.1"

var (
	// ErrPending allows polling Check, Recheck or Ready. Never poll Bootstrap.
	ErrPending = errors.New("commissioning evidence is not ready")
	// ErrEtcdActive directs the caller to read readiness only. It never grants a proof.
	ErrEtcdActive = errors.New("Talos reports a running etcd service or an existing member")
	// ErrAmbiguous means the RPC may have reached Talos. Only use Ready.
	ErrAmbiguous = errors.New("etcd bootstrap outcome unknown, do not repeat it")
	ErrRequest   = errors.New("invalid commissioning target or checkpoint")
	ErrProof     = errors.New("missing, changed or consumed commissioning proof")
	ErrProfile   = errors.New("expected private, pinned installation clients")
	ErrIdentity  = errors.New("installed system differs from the enrolled control plane")
	ErrEvidence  = errors.New("incomplete or contradictory commissioning evidence")
	ErrUnsafe    = errors.New("cannot establish a fresh, uninitialized etcd data directory and service")
)

type binding struct {
	intent, talos, kube [sha256.Size]byte
}

// Proof is an in-process capability. Copies share the same one-shot guard.
// It contains no credentials and cannot be reconstituted from disk.
type Proof struct {
	binding binding
	bootID  string
	used    *atomic.Bool
}

// BootID identifies the installed boot checked before consent. Compare it
// with the Debian boot ID when that independent evidence is available.
func (p *Proof) BootID() string {
	if p == nil {
		return ""
	}
	return p.bootID
}

// Check is read-only. Only installing can produce a bootstrap proof.
func Check(ctx context.Context, c intent.Config, dir string) (*Proof, error) {
	s, err := open(ctx, c, dir, intent.Installing)
	if err != nil {
		return nil, err
	}
	defer s.close()
	return s.check()
}

func (s *session) check() (*Proof, error) {
	id, err := s.inspect(false)
	if err != nil {
		return nil, err
	}
	return &Proof{binding: s.binding, bootID: id, used: new(atomic.Bool)}, nil
}

// Recheck is read-only. Revalidate the consent target after checkpointing
// starting-etcd. Bootstrap always repeats this observation immediately.
func (p *Proof) Recheck(ctx context.Context, c intent.Config, dir string) error {
	if !p.valid() {
		return ErrProof
	}
	s, err := open(ctx, c, dir, intent.StartingEtcd)
	if err != nil {
		return err
	}
	defer s.close()
	return s.recheck(p)
}

func (p *Proof) valid() bool {
	return p != nil && p.used != nil && !p.used.Load() && intent.UUID(p.bootID)
}

func (s *session) recheck(p *Proof) error {
	if !p.valid() || s.binding != p.binding {
		return ErrProof
	}
	id, err := s.inspect(false)
	if err != nil {
		return err
	}
	if !p.valid() || id != p.bootID {
		return ErrProof
	}
	return s.ctx.Err()
}

// Bootstrap consumes an in-memory proof and never retries the RPC.
// A nil error confirms RPC acknowledgement only.
func Bootstrap(ctx context.Context, c intent.Config, dir string, p *Proof, verify func(context.Context) error) error {
	if verify == nil || !p.valid() {
		return ErrProof
	}
	s, err := open(ctx, c, dir, intent.StartingEtcd)
	if err != nil {
		return err
	}
	defer s.close()
	return s.bootstrap(p, verify)
}

func (s *session) bootstrap(p *Proof, verify func(context.Context) error) error {
	if verify == nil {
		return ErrProof
	}
	if err := s.recheck(p); err != nil {
		return err
	}
	if !p.used.CompareAndSwap(false, true) {
		return ErrProof
	}
	// The completed remote checks can outlive the caller's Git revision.
	if err := verify(s.ctx); err != nil {
		return err
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if err := s.dispatch(); err != nil || s.ctx.Err() != nil {
		return errors.Join(ErrAmbiguous, s.ctx.Err())
	}
	return nil
}

// Ready is read-only and can be called after a process restart. It returns
// the authenticated kube-system UID only after independent readiness checks.
func Ready(ctx context.Context, c intent.Config, dir string) (string, error) {
	s, err := open(ctx, c, dir, intent.StartingEtcd)
	if err != nil {
		return "", err
	}
	defer s.close()
	return s.ready()
}

func (s *session) ready() (string, error) {
	id, err := s.inspect(true)
	if err != nil {
		return "", err
	}
	uid, err := s.kubernetesIdentity(id)
	if err != nil {
		return "", err
	}
	if s.m.tunnel != nil {
		if err := s.network(); err != nil {
			return "", err
		}
	}
	current, err := s.boot()
	if err != nil {
		return "", err
	}
	if current != id {
		return "", ErrIdentity
	}
	if err := s.ctx.Err(); err != nil {
		return "", err
	}
	return uid, nil
}

// The physical uplink always retains Machine.Address. RPC metadata follows
// the installed client endpoint, while etcd and Kubernetes use the node IP.
type enrollment struct {
	intent.Machine
	clientIP, nodeIP string
	tunnel           *tunnel
}

type tunnel struct {
	intent.Tunnel
	listenPort uint16
}

func target(c intent.Config, phase string) (enrollment, [sha256.Size]byte, error) {
	trust := c.Cluster.Trust
	if trust.SystemUID != "" || trust.Joining != "" || trust.Pending != phase || c.ValidateCredentials() != nil ||
		c.Cluster.Talos != artifacts.Version || c.Cluster.Kubernetes != kubernetes ||
		len(c.Enrolled().Machines) != 1 || (phase != intent.Installing && phase != intent.StartingEtcd) {
		return enrollment{}, [sha256.Size]byte{}, ErrRequest
	}
	name := c.InstallTarget()
	m := enrollment{Machine: c.Machines[name], clientIP: c.ClientAddress(name), nodeIP: c.NodeAddress(name)}
	if m.Role != "controlplane" || m.Uplink() == "" ||
		!netip.MustParseAddr(m.Address).Is4() || m.Provisioning != nil && m.Provisioning.AdminIPv4 == m.Address+"/32" {
		return enrollment{}, [sha256.Size]byte{}, ErrRequest
	}
	if c.Tunnel != nil {
		endpoint, err := netip.ParseAddrPort(c.Tunnel.Endpoint)
		if err != nil || c.Tunnel.Hub != name || m.Uplink() == "wg0" {
			return enrollment{}, [sha256.Size]byte{}, ErrRequest
		}
		// Freeze the public identities used during remote checks.
		m.tunnel = &tunnel{Tunnel: *c.Tunnel, listenPort: endpoint.Port()}
		m.tunnel.Peers = maps.Clone(c.Tunnel.Peers)
		// Initial boot installs only management access. External peers are
		// reconciled once the control plane has an authenticated cluster UID.
		m.tunnel.External = nil
		if c.Tunnel.Operator != nil {
			op := *c.Tunnel.Operator
			m.tunnel.Operator = &op
		}
	}
	// Bind the entire inventory, including waiting worker declarations.
	// The phase transition is the only permitted change between check and use.
	c.Cluster.Trust.Pending = intent.Installing
	raw, err := json.Marshal(c)
	if err != nil {
		return enrollment{}, [sha256.Size]byte{}, ErrRequest
	}
	return m, sha256.Sum256(raw), nil
}
