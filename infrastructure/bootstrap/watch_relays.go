package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/machines/peering"
	"github.com/theking90000/chomage/infrastructure/networking"
	"github.com/theking90000/chomage/infrastructure/networking/management"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

// Run on a trusted host outside Kubernetes. Retain only temporary clients,
// the private recovery tunnel and read-only Git access between observations.
func watchRelays(ctx context.Context, network, ns string, out io.Writer) error {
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
	var uid, last string
	for ctx.Err() == nil {
		gateway, err := management.Select(ctx, base, 50000)
		var status string
		if err == nil {
			status, err = reconcileRelays(ctx, source, configs[gateway], dirs[gateway], network, ns, &uid)
		}
		if err != nil {
			status = "indirect connectivity unknown, " + err.Error()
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

func reconcileRelays(ctx context.Context, source gitaccess.Source, c intent.Config, dir, network, ns string, uid *string) (string, error) {
	lock, err := gitaccess.LockCheckout(source.Directory())
	if err != nil {
		return "", err
	}
	defer lock.Close()
	verify := source.Clean
	if *uid == "" {
		verify = source.Verify
	}
	if err := verify(ctx); err != nil {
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
	var targets []relayTarget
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
		targets = append(targets, relayTarget{name, from, a})
	}
	if len(targets) == 0 {
		return "", errProbe
	}
	a := targets[0].access
	pods, err := probePods(ctx, a, ns)
	if err != nil {
		return "", err
	}
	return runTrial(t, targets, time.Now(), func(name, ip string) (bool, error) {
		return probeForwarding(ctx, a, ns, pods[c.Machines[name].Hostname], t.LinkName(), ip)
	}, func(ip string) (bool, error) {
		name := t.Members[ip].Machine
		wait, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		m, _, _, err := observe.InspectRelayPeer(wait, c, dir, name, t)
		if errors.Is(err, observe.ErrTalosUnavailable) || errors.Is(err, context.DeadlineExceeded) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("relay %s, %w", name, err)
		}
		if live.Nodes[name] != m.Identity.UUID {
			return false, errors.New("relay hardware differs from the enrolled node")
		}
		return true, nil
	}, func(selected string) error {
		if err := source.Verify(ctx); err != nil {
			return err
		}
		for _, change := range targets {
			if change.from != selected {
				if err := peering.SwitchRelay(ctx, c, change.access, change.name, t, change.from, selected, source.Verify); err != nil {
					return err
				}
			}
		}

		return nil
	})
}

type relayTarget struct {
	name, from string
	access     observe.Access
}

func runTrial(t *intent.Tunnel, targets []relayTarget, now time.Time, probe func(string, string) (bool, error), reachable func(string) (bool, error), change func(string) error) (string, error) {
	// Probe each ordered pair. An unavailable monitoring dependency must
	// never become a failure vote against a functioning network.
	active := targets[0].from
	forwarding := true
	for _, src := range targets {
		if src.from != active {
			active = "" // interrupted switch
		}
		ok, err := checkDestinations(t.Members, t.Peers[src.name].Address, func(ip string) (bool, error) {
			return probe(src.name, ip)
		})
		if err != nil {
			return "", err
		}
		forwarding = forwarding && ok
	}
	// Reachability only qualifies a candidate for a trial. Never report
	// recovery until the next kernel read and fresh end-to-end probes.
	selected, err := networking.RelayTrial(t.Members.Relays(), active, forwarding, now, reachable)

	if err != nil {
		return "", err
	}
	if forwarding && active != "" && active == selected {
		return "verified bidirectional traffic through " + active, nil
	}
	if selected == "" || selected == active {
		return "indirect connectivity unavailable, no verified forwarding path", nil
	}
	if err := change(selected); err != nil {
		return "", err
	}
	return "indirect connectivity unavailable, trying " + selected + " pending kernel and traffic checks", nil
}

// Always probe indirect destinations, never the relay as a stand-in. Keep
// checking after loss so a later execution error can still veto a change.
func checkDestinations(t intent.Topology, local string, probe func(string) (bool, error)) (bool, error) {
	all, found := true, false
	for _, ip := range slices.Sorted(maps.Keys(t)) {
		if ip == local || t[ip].Endpoint != "" {
			continue
		}
		ok, err := probe(ip)
		if err != nil {
			return false, err
		}
		found, all = true, all && ok
	}
	if !found {
		return false, errProbe
	}
	return all, nil
}
