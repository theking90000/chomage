// Package editor validates and publishes explicitly requested resource edits.
package editor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/github"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

const createUsage = `Usage
  chomage create machine|network|networkmember|clustermember|clusteraccess|registry

Review one diff, commit and push. A NetworkMember includes a new WireGuard Key.
A private Registry includes its encrypted pull credential.
For ghcr.io, gh can help set up a read-only token.
`

func Edit(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := io.WriteString(out, createUsage)
		return err
	}
	if len(args) != 1 {
		return errors.New(createUsage)
	}
	kind := strings.ToLower(args[0])
	switch kind {
	case "machine", "network", "networkmember", "clustermember", "clusteraccess", "registry":
	default:
		return errors.New(createUsage)
	}
	files, err := intent.ReadFiles(".")
	if err != nil {
		return err
	}
	c, err := files.Draft()
	if err != nil {
		return err
	}
	keys, err := profile.OpenDesired(ctx, ".", c)
	if err != nil {
		return err
	}
	defer keys.Close()
	return prepare(ctx, ".", c, keys, review.Terminal{Out: out}, kind)
}

type form struct{ review.Terminal }

func (t form) ask(ctx context.Context, question string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if _, err := fmt.Fprint(t.Out, question, " "); err != nil {
		return "", review.ErrDeclined
	}
	answer, err := t.Line(ctx)
	if err != nil {
		return "", err
	}
	return answer, ctx.Err()
}

func (t form) askDefault(ctx context.Context, label, fallback string) (string, error) {
	if fallback != "" {
		label += " [" + fallback + "]"
	}
	answer, err := t.ask(ctx, label)
	if err == nil && answer == "" {
		return fallback, nil
	}
	return answer, err
}

func soleName[T any](resources map[string]T) string {
	if len(resources) == 1 {
		for name := range resources {
			return name
		}
	}
	return ""
}

func (t form) declare(ctx context.Context, files intent.Files, c intent.Config, keys *profile.Session, kind string) error {
	var name string
	var spec any
	var err error
	switch kind {
	case "registry":
		kind = "Registry"
		label, def := "Registry name", "private"
		if active := c.PullRegistry(); c.Registry != "" && active.Credential == "" && active.Host() == "ghcr.io" && github.Available() {
			label, def = "Registry name (keep the current name to add a pull credential)", c.Registry
		}
		name, err = t.askDefault(ctx, label, def)
		if err != nil {
			return err
		}
		r, existing := c.Registries[name]
		if existing {
			if r.Credential != "" {
				return errors.New("this Registry already has a credential")
			}
			fmt.Fprintln(t.Out, "Adding a pull credential to", r.Repository)
		} else {
			r.Repository, err = t.askDefault(ctx, "Registry repository prefix", intent.DefaultRegistry)
			if err != nil {
				return err
			}
		}
		if !r.Valid() || !intent.Name(name) {
			return errors.New("invalid Registry name or repository prefix")
		}
		user, token, e := t.registryLogin(ctx, r.Host())
		if e != nil {
			return e
		}
		defer clear(token)
		if user != "" {
			r.Credential = name + "-pull"
			return keys.AddRegistryCredential(files, name, r, user, token)
		}
		if existing {
			return nil
		}
		spec = r
	case "machine":
		kind = "Machine"
		name, spec, err = t.machine(ctx)
		if err != nil {
			return err
		}
	case "network":
		kind = "Network"
		defaultName, defaultSubnet := "", ""
		if len(c.Networks) == 0 {
			defaultName, defaultSubnet = "backbone", "10.68.0.0/24"
		}
		name, err = t.askDefault(ctx, "Network name", defaultName)
		if err != nil {
			return err
		}
		subnet, e := t.askDefault(ctx, "Private IPv4 subnet", defaultSubnet)
		if e != nil {
			return e
		}
		if first := soleName(c.Networks); first != "" && c.Cluster.Network == "" {
			if err := files.SelectNetwork(first); err != nil {
				return err
			}
		}
		spec = intent.Network{Subnet: subnet}
	case "networkmember":
		kind = "NetworkMember"
		var member intent.NetworkMember
		member.Network, err = t.askDefault(ctx, "Network name", soleName(c.Networks))
		if err != nil {
			return err
		}
		if _, ok := c.Networks[member.Network]; !ok {
			return errors.New("unknown Network")
		}
		machine := soleName(c.Machines)
		label := "Machine name (blank for an external peer)"
		if machine != "" {
			label = "Machine name (type - for an external peer)"
		}
		member.Machine, err = t.askDefault(ctx, label, machine)
		if err != nil {
			return err
		}
		if member.Machine == "-" {
			member.Machine = ""
		}
		if member.Machine != "" {
			if _, ok := c.Machines[member.Machine]; !ok {
				return errors.New("unknown Machine")
			}
		}
		def := ""
		if member.Machine != "" {
			def = member.Machine + "-" + member.Network
		}
		name, err = t.askDefault(ctx, "NetworkMember name", def)
		if err != nil {
			return err
		}
		member.Address, err = t.ask(ctx, "Private IPv4 address in "+c.Networks[member.Network].Subnet)
		if err != nil {
			return err
		}
		member.Endpoint, err = t.ask(ctx, "Reachable IPv4:UDP-port (blank for outbound only)")
		if err != nil {
			return err
		}
		if member.Endpoint != "" {
			relay, e := t.askDefault(ctx, "Allow forwarding between peers (yes/no)", "no")
			if e != nil {
				return e
			}
			switch strings.ToLower(relay) {
			case "yes", "y":
				member.Relay = true
			case "no", "n":
			default:
				return errors.New("expected yes or no")
			}
		}
		routes, e := t.ask(ctx, "Private IPv4 routes via this member (comma-separated, blank for none)")
		if e != nil {
			return e
		}
		if routes != "" {
			for _, route := range strings.Split(routes, ",") {
				member.Routes = append(member.Routes, strings.TrimSpace(route))
			}
		}
		member.Key = name + "-wireguard"
		key, e := keys.NewWireKey(member.Key)
		if e != nil {
			return e
		}
		_, err = files.Declare(kind, name, member, key)
		return err
	case "clusteraccess":
		kind = "ClusterAccess"
		member, e := t.askDefault(ctx, "NetworkMember name", soleName(c.NetworkMembers))
		if e != nil {
			return e
		}
		if _, ok := c.NetworkMembers[member]; !ok {
			return errors.New("unknown NetworkMember")
		}
		name, err = t.askDefault(ctx, "ClusterAccess name", member)
		if err != nil {
			return err
		}
		apis, e := t.ask(ctx, "Control plane APIs (kubernetes, talos or both separated by a comma)")
		if e != nil {
			return e
		}
		grant := intent.ClusterAccess{Cluster: c.Cluster.Name, NetworkMember: member}
		for _, api := range strings.Split(apis, ",") {
			grant.APIs = append(grant.APIs, strings.TrimSpace(api))
		}
		spec = grant
	case "clustermember":
		kind = "ClusterMember"
		machine, e := t.askDefault(ctx, "Machine name", soleName(c.Machines))
		if e != nil {
			return e
		}
		role := "controlplane"
		if len(c.ControlPlanes()) > 0 {
			role = "worker"
		}
		role, err = t.askDefault(ctx, "Cluster role (controlplane/worker)", role)
		if err != nil {
			return err
		}
		name = machine + "-" + c.Cluster.Name
		spec = intent.ClusterMember{Machine: machine, Cluster: c.Cluster.Name, Role: role}
	default:
		return errors.New(createUsage)
	}
	_, err = files.Declare(kind, name, spec)
	return err
}
