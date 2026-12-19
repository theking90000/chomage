package installation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

const createUsage = `Usage
  chomage create machine|network|networkmember|clustermember|registry

Review one diff, commit and push. A NetworkMember includes a new WireGuard Key.
A private Registry includes its encrypted pull credential.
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
	case "machine", "network", "networkmember", "clustermember", "registry":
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
	return prepare(ctx, ".", c, keys, terminal{out: out}, kind)
}

func (t terminal) askDefault(ctx context.Context, label, fallback string) (string, error) {
	if fallback != "" {
		label += " [" + fallback + "]"
	}
	answer, err := t.ask(ctx, label)
	if err == nil && answer == "" {
		return fallback, nil
	}
	return answer, err
}

func (t terminal) declare(ctx context.Context, files intent.Files, c intent.Config, keys *profile.Session, kind string) error {
	var name string
	var spec any
	var err error
	switch kind {
	case "registry":
		kind = "Registry"
		name, err = t.askDefault(ctx, "Registry name", "chomage")
		if err != nil {
			return err
		}
		repo, e := t.askDefault(ctx, "Registry repository prefix", "ghcr.io/theking90000/chomage")
		if e != nil {
			return e
		}
		r := intent.Registry{Repository: repo}
		if !r.Valid() || !intent.Name(name) {
			return errors.New("invalid Registry name or repository prefix")
		}
		user, e := t.ask(ctx, "Pull username (blank for public packages)")
		if e != nil {
			return e
		}
		if user != "" {
			r.Credential = name + "-pull"
			tty, e := os.OpenFile("/dev/tty", os.O_RDWR, 0)
			if e != nil {
				return errors.New("a private terminal is required to read the pull token")
			}
			defer tty.Close()
			fmt.Fprint(tty, "Read-only registry token or password ")
			token, e := term.ReadPassword(int(tty.Fd()))
			fmt.Fprintln(tty)
			defer clear(token)
			if e != nil {
				return errors.New("private registry input interrupted")
			}
			if e = keys.AddRegistryKey(files, r, user, token); e != nil {
				return e
			}
		}
		spec = r
	case "machine":
		kind = "Machine"
		id, target, e := t.machine(ctx)
		if e != nil {
			return e
		}
		name = id
		m := intent.Machine{Address: target.Address}
		if target.User != "debian" || target.Port != 22 {
			m.Provisioning = &intent.Provisioning{User: target.User, Port: target.Port}
		}
		spec = m
	case "network":
		kind = "Network"
		name, err = t.askDefault(ctx, "Network name", "backbone")
		if err != nil {
			return err
		}
		subnet, e := t.askDefault(ctx, "Private IPv4 subnet", "10.68.0.0/24")
		if e != nil {
			return e
		}
		spec = intent.Network{Subnet: subnet}
	case "networkmember":
		kind = "NetworkMember"
		var member intent.NetworkMember
		member.Network, err = t.ask(ctx, "Network name")
		if err != nil {
			return err
		}
		if _, ok := c.Networks[member.Network]; !ok {
			return errors.New("unknown Network")
		}
		member.Machine, err = t.ask(ctx, "Machine name (blank for an external peer)")
		if err != nil {
			return err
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
		member.Key = name + "-wireguard"
		if err = keys.AddWireKey(files, member.Key); err != nil {
			return err
		}
		spec = member
	case "clustermember":
		kind = "ClusterMember"
		machine, e := t.ask(ctx, "Machine name")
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
