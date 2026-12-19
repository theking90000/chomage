package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
	"github.com/theking90000/chomage/infrastructure/networking/management"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

// Run on a trusted host outside Kubernetes. Retain only temporary clients,
// the private recovery tunnel and read-only Git access between observations.
func watchRelays(ctx context.Context, network string, out io.Writer) error {
	files, err := intent.ReadFiles(".")
	if err != nil {
		return err
	}
	c, err := files.Draft()
	if err != nil {
		return err
	}
	repo, err := gitaccess.OpenCheckout(ctx, ".", c)
	if err != nil {
		return err
	}
	session, err := profile.OpenDesired(ctx, ".", c)
	if err != nil {
		return err
	}
	defer session.Close()
	base, err := session.Bootstrap(ctx)
	if err != nil {
		return err
	}
	t := base.Additional[network]
	if network == base.Tunnel.Name {
		t = base.Tunnel
	}
	if t == nil || len(t.Members.Relays()) < 2 {
		return errors.New("select a managed network with at least two authorized relays")
	}
	outbound, managed := 0, 0
	for _, m := range t.Members {
		if m.Endpoint == "" {
			outbound++
			if base.Machines[m.Machine].Role != "" {
				managed++
			}
		}
		if m.Relay && base.Machines[m.Machine].Role == "" {
			return errors.New("Talos monitoring requires managed relays, use watch wireguard on external peers")
		}
	}
	if outbound < 2 || managed == 0 {
		return errors.New("this network has no managed outbound peers with indirect destinations")
	}
	ctx, stop, err := management.Open(ctx, base, session)
	if err != nil {
		return err
	}
	defer stop()
	configs, dirs, err := session.GatewayProfiles(ctx, base)
	if err != nil {
		return err
	}
	remote := gitaccess.Remote{Directory: repo.Directory(), Profile: dirs[base.Tunnel.Hub], URL: c.GitOps.Repository}
	source := repo.Source(c, remote.Head)
	if err := source.Verify(ctx); err != nil {
		return err
	}
	var uid, last string
	for ctx.Err() == nil {
		gateway, err := management.Select(ctx, base, 50000)
		var status string
		if err == nil {
			status, err = reconcileRelays(ctx, source, configs[gateway], dirs[gateway], network, &uid)
		}
		if err != nil {
			status = "indirect connectivity unverified, " + err.Error()
		}
		if status != last {
			fmt.Fprintln(out, network, status)
			last = status
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(10 * time.Second):
		}
	}
	return nil
}

func reconcileRelays(ctx context.Context, source gitaccess.Source, c intent.Config, dir, network string, uid *string) (string, error) {
	lock, err := gitaccess.LockCheckout(source.Directory())
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := source.Clean(ctx); err != nil {
		return "", err
	}
	live, err := observe.InspectMembership(ctx, c, dir)
	if err != nil {
		return "", err
	}
	if !intent.UUID(live.UID) || *uid != "" && live.UID != *uid {
		return "", errors.New("cluster identity changed, verify the checkout and live cluster")
	}
	*uid = live.UID
	c.Cluster.Trust.SystemUID = live.UID
	t := c.Additional[network]
	if network == c.Tunnel.Name {
		t = c.Tunnel
	}
	// The selected Talos proxy reaches every managed relay directly.
	// An API response alone is insufficient. Verify the enrolled host,
	// network identity and direct peer configuration before selecting it.
	var selected string
	for _, ip := range t.Members.Relays() {
		name := t.Members[ip].Machine
		wait, cancel := context.WithTimeout(ctx, 6*time.Second)
		m, _, _, err := observe.InspectRelayPeer(wait, c, dir, name, t)
		cancel()
		if err == nil && live.Nodes[name] == m.Identity.UUID {
			selected = ip
			break
		}
		if err != nil && !errors.Is(err, observe.ErrTalosUnavailable) && !errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("relay %s, %w", name, err)
		}
		if err == nil {
			return "", errors.New("relay hardware differs from the enrolled node")
		}
	}
	if selected == "" {
		return "indirect connectivity unavailable, no verified relay is reachable", nil
	}

	type target struct {
		name, from string
		access     observe.Access
	}
	var changes []target
	state := intent.Installation{SystemUID: live.UID, Machines: c.Machines}
	c = state.View(c)
	for _, name := range c.Names() {
		peer, ok := t.Peers[name]
		if !ok || t.Members[peer.Address].Endpoint != "" {
			continue
		}
		m, a, from, err := observe.InspectRelayPeer(ctx, c, dir, name, t)
		if err != nil {
			return "", fmt.Errorf("%s, %w", name, err)
		}
		if live.Nodes[name] != m.Identity.UUID {
			return "", errors.New("outbound peer hardware differs from the enrolled node")
		}
		c.Machines[name] = m
		if from != selected {
			changes = append(changes, target{name, from, a})
		}
	}
	for _, change := range changes {
		if err := peering.SwitchRelay(ctx, c, change.access, change.name, t, change.from, selected, source.Verify); err != nil {
			return "", err
		}
	}
	if len(changes) > 0 {
		return "switched indirect routes to " + selected + ", awaiting kernel verification", nil
	}
	return "verified indirect routes through " + selected, nil
}
