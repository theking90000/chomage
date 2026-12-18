package installation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/gitaccess"
)

const createUsage = `Usage
  bootstrap create [machine|tunnel]

Create an editable YAML resource in a local commit on main. Run this in the
instance checkout. With no kind, choose interactively. Create the first
Machine before its Tunnel, then add workers. Run bootstrap to review
publication and enrollment. Creation needs no password or network.
`

// Create only needs the public draft and local checkout. It deliberately
// has no session, upstream client or machine operations.
func Create(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := io.WriteString(out, createUsage)
		return err
	}
	var kind string
	if len(args) == 1 {
		kind = strings.ToLower(args[0])
	}
	if len(args) > 1 || len(args) == 1 && kind != "machine" && kind != "tunnel" {
		return errors.New("use bootstrap create [machine|tunnel]")
	}
	lock, err := lockCheckout(".")
	if err != nil {
		return err
	}
	defer lock.Close()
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
	ui, tty, err := privateTerminal()
	if err != nil {
		return err
	}
	defer tty.Close()
	if _, err := ui.declare(ctx, &repo, c, kind); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Run bootstrap --validate to check the draft or bootstrap to review publication and enrollment.")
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
		return "", spec, errors.New("create the control plane Machine first with bootstrap create machine")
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

// Both the explicit command and the empty-inventory path create the same
// draft. The local commit survives a cancelled publication or failed SSH
// check. A declaration never records a key or a discovered hardware fact.
func (t terminal) declare(ctx context.Context, repo *gitaccess.Checkout, c intent.Config, kind string) (intent.Config, error) {
	if c.Cluster.Trust.Pending != "" {
		return c, errors.New("finish the current installation before changing the inventory")
	}
	if kind == "" {
		choice := "machine"
		if len(c.Machines) != 0 && c.Tunnel == nil && c.Cluster.Trust == (intent.Trust{}) {
			choice = "tunnel"
		}
		answer, err := t.askDefault(ctx, "Resource kind (machine or tunnel)", choice)
		if err != nil {
			return c, err
		}
		kind = strings.ToLower(answer)
	}
	if _, err := fmt.Fprintln(t.out, "This saves a local YAML commit only. Press Ctrl+C to cancel before the last answer."); err != nil {
		return c, err
	}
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
	files, err := intent.ReadFiles(repo.Directory())
	if err != nil {
		return c, err
	}
	path, err := files.Declare(kind, name, spec)
	if err != nil {
		return c, err
	}
	draft, err := files.Draft()
	if err != nil {
		return c, err
	}
	next, err := repo.Checkpoint(ctx, c, files, "Declare "+kind+" "+name)
	if err != nil {
		return c, err
	}
	*repo = next
	_, err = fmt.Fprintf(t.out, "Saved %s %s in %s on local main at %.12s. Nothing pushed.\n", kind, name, path, next.Revision())
	return draft, err
}
