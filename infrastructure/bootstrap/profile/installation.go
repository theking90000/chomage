package profile

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net/netip"
	"reflect"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

var errDesired = errors.New("instance differs from the verified declarations or encrypted Key resources")

// MachineSSH returns a temporary copy for Debian enrollment only.
func (s *Session) MachineSSH() []byte {
	return bytes.Clone(s.files["ssh"])
}

func (s *Session) matches(c instance.Config) bool {
	return s != nil && s.runtime != nil && s.pair != nil && runtimeSubset(*s.runtime, c)
}

// A runtime projection can resolve unknown hardware and omit waiting
// workers. It cannot change a reviewed constraint, endpoint or key.
func runtimeSubset(full, c instance.Config) bool {
	pins := full.Cluster.Trust
	t := c.Cluster.Trust
	if t.TalosCA != pins.TalosCA || t.KubernetesCA != pins.KubernetesCA ||
		c.ValidateAccess() != nil || (full.Tunnel == nil) != (c.Tunnel == nil) {
		return false
	}
	for name, actual := range c.Machines {
		expected, ok := full.Machines[name]
		if !ok || !matchesMachine(name, expected, actual) {
			return false
		}
	}
	state := instance.Installation{Machines: c.Machines, SystemUID: t.SystemUID, Joining: t.Joining, Pending: t.Pending}
	full.Cluster.Trust.ServiceAccountIssuer = t.ServiceAccountIssuer
	return reflect.DeepEqual(c, state.View(full))
}

func matchesMachine(name string, want, got coreapi.Machine) bool {
	if reflect.DeepEqual(want, got) {
		return true
	}
	if got.Provisioning != nil {
		return want.MatchesDiscovery(name, got)
	}
	// The authenticated Talos inventory has no Debian SSH settings.
	host := want.NodeHostname(name)
	return got.ObservedLink != "" && got.Address != "" && !got.NeedsDiscovery() &&
		want.Role == got.Role && host == got.Hostname &&
		(want.Arch == "" || want.Arch == got.Arch) && (want.Firmware == "" || want.Firmware == got.Firmware) &&
		(want.NeedsDiscovery() || want.Identity == got.Identity)
}

func clientRequest(c instance.Config, signers []byte) (talosconfig.Request, error) {
	if !c.Tunnel.HasManagementPeer() || len(signers) == 0 {
		return talosconfig.Request{}, errOwner
	}
	endpoint, err := netip.ParseAddr(c.NodeAddress(c.Tunnel.Hub))
	if err != nil || !endpoint.Is4() {
		return talosconfig.Request{}, errOwner
	}
	return talosconfig.Request{
		Name: c.Cluster.Name, TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Role: "controlplane", Endpoint: endpoint, NodeCount: len(c.ControlPlanes()), Secrets: signers,
	}, nil
}

// Client profiles combine the declared endpoint with credentials issued by
// the existing signers. These profiles live only for this invocation.
func (s *Session) issueClients(ctx context.Context, c *instance.Config) (*observe.Profiles, error) {
	r, err := clientRequest(*c, s.files["talos-secrets.yaml"])
	if err != nil {
		return nil, err
	}
	pins, tc, kc, err := talosconfig.InitialClients(ctx, r)
	if err != nil {
		return nil, err
	}
	c.Cluster.Trust = pins
	if err := observe.CheckProfiles(*c, tc, kc); err != nil {
		clear(tc)
		clear(kc)
		return nil, err
	}
	return &observe.Profiles{Talos: tc, Kubernetes: kc}, nil
}

// KubernetesTLS supplies only the verified invocation's client credential
// for private API readiness checks. No signing key leaves the profile.
func (s *Session) KubernetesTLS(c instance.Config) (*tls.Config, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(s.pair.Kubernetes)
	if err != nil || cfg.Insecure || cfg.ServerName != instance.KubernetesServerName || len(cfg.CAData) == 0 || len(cfg.CertData) == 0 || len(cfg.KeyData) == 0 {
		return nil, errDesired
	}
	t, err := rest.TLSConfigFor(cfg)
	if err != nil {
		return nil, errDesired
	}
	return t, nil
}

func (s *Session) installationMatches(c instance.Config) bool {
	return s.matches(c) && c.ValidateCredentials() == nil
}

// MachineConfig renders only for a caller-verified in-memory installation
// target. The caller clears the result after transfer to Debian.
func (s *Session) MachineConfig(ctx context.Context, c instance.Config) ([]byte, error) {
	name := c.InstallTarget()
	if !s.installationMatches(c) || c.Cluster.Trust.Pending != instance.Installing ||
		!s.runtime.Machines[name].MatchesDiscovery(name, c.Machines[name]) {
		return nil, errDesired
	}
	key, err := s.tunnelKey(c, name)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	build := talosconfig.InstallationRequest
	if c.Machines[name].Role == "worker" {
		build = talosconfig.WorkerRequest
	}
	r, err := build(c, key)
	if err != nil {
		return nil, err
	}
	defer clear(r.NetworkPatch)
	if err := r.AttachNetworks(c, name, s.wire); err != nil {
		return nil, err
	}
	r.Secrets = s.files["talos-secrets.yaml"]
	return talosconfig.Generate(ctx, r)
}
