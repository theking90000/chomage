package talos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"reflect"
	"slices"

	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/container"
	nw "github.com/siderolabs/talos/pkg/machinery/config/types/network"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	mc "github.com/siderolabs/talos/pkg/machinery/resources/config"
	netres "github.com/siderolabs/talos/pkg/machinery/resources/network"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
)

// Refuse to overwrite a staged change or a temporary trial.
func (s session) active(ctx context.Context) ([]config.Document, [32]byte, error) {
	var zero [32]byte
	set, err := safe.StateListAll[*mc.MachineConfig](ctx, s.COSI)
	if err != nil {
		return nil, zero, errEvidence
	}
	var active, saved *mc.MachineConfig
	for c := range set.All() {
		switch c.Metadata().ID() {
		case mc.ActiveID:
			active = c
		case mc.PersistentID:
			saved = c
		default:
			return nil, zero, errConflict
		}
	}
	if active == nil || saved == nil && active.Metadata().Version().String() != "1" {
		return nil, zero, errEvidence
	}
	raw, err := active.Container().EncodeBytes()
	if err != nil {
		return nil, zero, errEvidence
	}
	defer clear(raw)
	if saved != nil {
		b, err := saved.Container().EncodeBytes()
		defer clear(b)
		if err != nil || !bytes.Equal(b, raw) {
			return nil, zero, errEvidence
		}
	}
	return slices.Clone(active.Container().Documents()), sha256.Sum256(raw), nil
}

func (t target) peers(ctx context.Context, api dynamic.Interface, s session, boot string) (base.Result, error) {
	// TODO: not designed. Require current authority to read the entire
	// active configuration, including all embedded private material.
	if !mayReadConfiguration {
		return base.Result{}, errEvidence
	}
	docs, before, err := s.active(ctx)
	if err != nil {
		return base.Result{}, err
	}
	index := -1
	var rules []config.Document
	for i, d := range docs {
		switch v := d.(type) {
		case *nw.RuleConfigV1Alpha1, *nw.DefaultActionConfigV1Alpha1:
			rules = append(rules, d)
		case *nw.WireguardConfigV1Alpha1:
			if v.Name() == "wg0" {
				index = i
			}
		}
	}
	if index < 0 || !reflect.DeepEqual(rules, t.firewall()) {
		return base.Result{}, errConflict
	}
	actual := docs[index].(*nw.WireguardConfigV1Alpha1)
	key, err := base64.StdEncoding.Strict().DecodeString(actual.WireguardPrivateKey)
	defer clear(key)
	if err != nil || !matchesKey(key, t.node.PublicKey) {
		return base.Result{}, errConflict
	}
	want := t.link(t.node.Topology.Peers)
	want.WireguardPrivateKey = actual.WireguardPrivateKey
	if reflect.DeepEqual(actual, want) {
		if err := t.verifyLink(ctx, s, want); err != nil {
			return base.Result{}, err
		}
		return base.Result{State: base.Converged}, nil
	}

	// Only change peers and their routes. Preserve the active path and
	// withhold any removal until ownership and withdrawal are established.
	edited := actual.DeepCopy()
	edited.WireguardPeers = want.WireguardPeers
	edited.LinkRoutes = want.LinkRoutes
	if !reflect.DeepEqual(edited, want) {
		return base.Result{}, errConflict
	}
	for _, p := range actual.WireguardPeers {
		if !slices.ContainsFunc(want.WireguardPeers, func(q nw.WireguardPeer) bool { return reflect.DeepEqual(p, q) }) {
			return base.Result{State: base.Blocked, Message: "peer change requires verified withdrawal and recovery"}, nil
		}
	}
	for _, r := range actual.LinkRoutes {
		if !slices.ContainsFunc(want.LinkRoutes, func(q nw.RouteConfig) bool { return reflect.DeepEqual(r, q) }) {
			return base.Result{}, errConflict
		}
	}
	if err := t.verifyLink(ctx, s, actual); err != nil {
		return base.Result{}, err
	}
	docs[index] = edited
	return t.extend(ctx, api, s, boot, before, docs)
}

func (t target) extend(ctx context.Context, api dynamic.Interface, s session, boot string, before [32]byte, docs []config.Document) (base.Result, error) {
	cfg, err := container.New(docs...)
	if err != nil {
		return base.Result{}, errConfig
	}
	if _, err = cfg.ValidateAsClient(metal{}, validation.WithLocal(), validation.WithStrict()); err != nil {
		return base.Result{}, errConfig
	}
	data, err := cfg.Bytes()
	if err != nil {
		return base.Result{}, errConfig
	}
	defer clear(data)

	// TODO: not designed. Verify ownership and current permission for
	// this exact change, including the preview.
	if !mayExtendPeers {
		return base.Result{}, errEvidence
	}
	req := &machine.ApplyConfigurationRequest{Data: data, Mode: machine.ApplyConfigurationRequest_NO_REBOOT, DryRun: true}
	if err := t.recheck(ctx, api); err != nil {
		return base.Result{}, err
	}
	if _, err := s.ApplyConfiguration(ctx, req); err != nil {
		return base.Result{}, errors.New("Talos rejected network preview")
	}
	if err := t.recheck(ctx, api); err != nil {
		return base.Result{}, err
	}
	_, again, err := s.active(ctx)
	if err != nil || again != before {
		return base.Result{}, errEvidence
	}
	id, err := s.bootID(ctx)
	if err != nil || id != boot {
		return base.Result{}, errEvidence
	}
	// TODO: not designed. Recheck the grant and exclusive write authority
	// for this boot and unchanged baseline immediately before dispatch.
	if !stillAuthorized {
		return base.Result{}, errEvidence
	}
	req.DryRun = false
	_, writeErr := s.ApplyConfiguration(ctx, req)
	_, after, err := s.active(ctx)
	if err != nil || after != sha256.Sum256(data) {
		if writeErr != nil {
			return base.Result{}, errors.New("Talos network write unconfirmed")
		}
		return base.Result{State: base.Unknown, Message: "network change not yet verified"}, nil
	}
	return base.Result{State: base.Pending}, nil
}

// Compare kernel state too. A roaming peer's learned endpoint can change.
func (t target) verifyLink(ctx context.Context, s session, wg *nw.WireguardConfigV1Alpha1) error {
	// Match the node's active default policy as well as the declared
	// ingress documents. This cannot attest an upstream filter.
	chains, err := safe.StateListAll[*netres.NfTablesChain](ctx, s.COSI)
	if err != nil {
		return errEvidence
	}
	drops := false
	for chain := range chains.All() {
		c := chain.TypedSpec()
		if c.Hook == nethelpers.ChainHookInput && c.Policy == nethelpers.VerdictDrop {
			drops = true
		}
	}
	if !drops {
		return errEvidence
	}
	link, err := safe.StateGetByID[*netres.LinkStatus](ctx, s.COSI, "wg0")
	if err != nil {
		return errEvidence
	}
	current := link.TypedSpec().Wireguard
	if current.PublicKey != t.node.PublicKey || link.TypedSpec().MTU != wg.LinkMTU {
		return errConflict
	}
	expected := netres.WireguardSpec{ListenPort: wg.WireguardListenPort}
	for _, p := range wg.Peers() {
		expected.Peers = append(expected.Peers, netres.WireguardPeer{
			PublicKey: p.PublicKey(), AllowedIPs: p.AllowedIPs(), Endpoint: p.Endpoint().ValueOrZero(),
			PersistentKeepaliveInterval: p.PersistentKeepalive().ValueOrZero()})
	}
	current.Sort()
	expected.Sort()
	if !current.Equal(&expected) {
		return errEvidence
	}
	addr, err := safe.StateGetByID[*netres.AddressStatus](ctx, s.COSI, "wg0/"+t.node.Topology.Address)
	if err != nil || addr.TypedSpec().Address.String() != t.node.Topology.Address || addr.TypedSpec().LinkName != "wg0" {
		return errEvidence
	}
	routes, err := safe.StateListAll[*netres.RouteStatus](ctx, s.COSI)
	if err != nil {
		return errEvidence
	}
	for _, r := range wg.LinkRoutes {
		found := false
		for route := range routes.All() {
			v := route.TypedSpec()
			if v.Table == nethelpers.TableMain && v.Destination == r.RouteDestination.Prefix {
				if found || v.OutLinkName != "wg0" || v.Source != r.RouteSource.Addr {
					return errConflict
				}
				found = true
			}
		}
		if !found {
			return errEvidence
		}
	}
	return nil
}
