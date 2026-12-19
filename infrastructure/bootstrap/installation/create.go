package installation

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

const createUsage = `Usage
  chomage create [machine|tunnel]
  chomage publish

Create a resource interactively or publish existing YAML edits. Both commands
review the exact diff, commit and push without applying infrastructure changes.
`

func Edit(ctx context.Context, command string, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := io.WriteString(out, createUsage)
		return err
	}
	var kind string
	if command == "create" {
		kind = "machine"
		if len(args) == 1 {
			kind = strings.ToLower(args[0])
		}
		if len(args) > 1 || kind != "machine" && kind != "tunnel" {
			return errors.New("use chomage create [machine|tunnel]")
		}
	} else if command != "publish" || len(args) != 0 {
		return errors.New("use chomage publish")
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
	_, err = prepare(ctx, ".", c, keys, terminal{out: out}, kind)
	return err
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

func (t terminal) tunnel(ctx context.Context, c intent.Config) (string, intent.Tunnel, error) {
	var spec intent.Tunnel
	if c.Tunnel != nil {
		return "", spec, errors.New("a Tunnel already exists")
	}
	if c.Cluster.Trust != (intent.Trust{}) {
		return "", spec, errors.New("a Tunnel must be declared before the first enrollment")
	}
	planes := c.ControlPlanes()
	if len(planes) != 1 {
		return "", spec, errors.New("create the control plane Machine first with chomage create machine")
	}
	spec.Hub = planes[0]
	name, err := t.askDefault(ctx, "Tunnel name for hub "+spec.Hub, "backbone")
	if err != nil {
		return "", spec, err
	}
	var endpoint string
	if ip := c.Machines[spec.Hub].Address; intent.TransportSource(ip) {
		endpoint = ip + ":51820"
	}
	spec.Endpoint, err = t.askDefault(ctx, "Public WireGuard endpoint (IPv4:UDP-port)", endpoint)
	if err != nil {
		return "", spec, err
	}
	spec.Subnet, err = t.askDefault(ctx, "Private IPv4 subnet outside your existing networks", "10.68.0.0/24")
	return name, spec, err
}

// Collect only declared fields. Both the explicit create command and the
// first-run wizard operate on a private copy until the diff is approved.
func (t terminal) declare(ctx context.Context, files intent.Files, c intent.Config, kind string) (intent.Config, error) {
	var name string
	var spec any
	switch kind {
	case "machine":
		kind = "Machine"
		first := len(c.Machines) == 0
		if !first && c.Tunnel == nil {
			return c, errors.New("workers require a Tunnel declared before the first enrollment")
		}
		id, target, err := t.machine(ctx, first)
		if err != nil {
			return c, err
		}
		name = id
		role := "worker"
		if first {
			role = "controlplane"
		}
		spec = intent.Machine{Role: role, Address: target.Address, Provisioning: &intent.Provisioning{User: target.User, Port: target.Port}}
	case "tunnel":
		kind = "Tunnel"
		id, tunnel, err := t.tunnel(ctx, c)
		if err != nil {
			return c, err
		}
		name, spec = id, tunnel
	default:
		return c, errors.New("choose machine or tunnel")
	}
	if _, err := files.Declare(kind, name, spec); err != nil {
		return c, err
	}
	return files.Draft()
}

func (t terminal) firstMachine(ctx context.Context, files intent.Files, c intent.Config) (intent.Config, error) {
	err := t.interactive(func(t terminal) error {
		var err error
		c, err = t.declare(ctx, files, c, "machine")
		if err != nil {
			return err
		}
		answer, err := t.ask(ctx, "Use a WireGuard Tunnel for private access? [Y/n]")
		if err != nil {
			return err
		}
		switch strings.ToLower(answer) {
		case "", "y", "yes":
			c, err = t.declare(ctx, files, c, "tunnel")
			return err
		case "n", "no":
			return nil
		default:
			return errCancelled
		}
	})
	return c, err
}
