// Package editor validates and publishes explicitly requested resource edits.
package editor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

func createKinds() []string {
	kinds := []string{"machine", "network", "networkmember", "clustermember", "clusteraccess", "kubernetesaccess", "registry"}
	if distribution.Includes("updater") {
		kinds = append(kinds, "updatepolicy")
	}
	return kinds
}

func CreateCommand() string {
	return "chomage create " + strings.Join(createKinds(), "|")
}

func createUsage() string {
	usage := `Usage
  ` + CreateCommand() + `

Review one diff, commit and push. The first Network becomes the Cluster's
management network. A NetworkMember includes a new WireGuard Key.
KubernetesAccess grants namespaced or cluster-wide access. Run chomage to apply it before export.
A private Registry includes its encrypted pull credential. For the selected
Registry, propose the first missing platform release.
For ghcr.io, gh can help set up a read-only token.
`
	if distribution.Includes("updater") {
		usage += `You can add an UpdatePolicy when selecting the first release.
UpdatePolicy tracks a release range or OCI tag for one or more Applications.
Automatic policies for Chomage offer separate grants to publish and deploy pins.
`
	}
	return usage
}

func Edit(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := io.WriteString(out, createUsage())
		return err
	}
	if len(args) != 1 {
		return errors.New(createUsage())
	}
	kind := strings.ToLower(args[0])
	if !slices.Contains(createKinds(), kind) {
		return errors.New(createUsage())
	}
	files, err := resources.ReadFiles(".")
	if err != nil {
		return err
	}
	c, err := instance.Draft(files)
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

func (t form) optIn(ctx context.Context, question string) (bool, error) {
	answer, err := t.ask(ctx, question+" [y/N]")
	if err != nil {
		return false, err
	}
	switch strings.ToLower(answer) {
	case "", "n", "no":
		return false, nil
	case "y", "yes":
		return true, nil
	default:
		return false, errors.New("expected yes or no")
	}
}

func soleName[T any](resources map[string]T) string {
	if len(resources) == 1 {
		for name := range resources {
			return name
		}
	}
	return ""
}

func (t form) declare(ctx context.Context, files resources.Files, c instance.Config, keys *profile.Session, kind string) error {
	var name string
	var spec any
	var err error
	switch kind {
	case "registry":
		return t.registry(ctx, files, c, keys)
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
		if _, err := instance.StageDeclaration(files, distribution.ID(kind, name), networkingapi.Network{Subnet: subnet}); err != nil {
			return err
		}
		if len(c.Networks) == 0 {
			if err := instance.SelectNetwork(files, name); err != nil {
				return err
			}
			_, err = fmt.Fprintf(t.Out, "Network %s will be the management network for Cluster %s.\n", name, c.Cluster.Name)
		}
		return err
	case "networkmember":
		kind = "NetworkMember"
		var member networkingapi.NetworkMember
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
		_, err = instance.StageDeclaration(files, distribution.ID(kind, name), member, key)
		return err
	case "updatepolicy":
		name, err = t.ask(ctx, "UpdatePolicy name")
		if err != nil {
			return err
		}
		apps, err := t.askDefault(ctx, "Application names (comma-separated)", soleName(c.Applications))
		if err != nil {
			return err
		}
		names := strings.Split(apps, ",")
		for i := range names {
			names[i] = strings.TrimSpace(names[i])
		}
		return t.updatePolicy(ctx, files, c, name, names)
	case "kubernetesaccess":
		kind = "KubernetesAccess"
		name, err = t.ask(ctx, "KubernetesAccess name")
		if err != nil {
			return err
		}
		spec, err = t.kubernetesAccess(ctx)
		if err != nil {
			return err
		}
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
		grant := networkingapi.ClusterAccess{Cluster: c.Cluster.Name, NetworkMember: member}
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
		name = machine
		spec = coreapi.ClusterMember{Machine: machine, Role: role}
	default:
		return errors.New(createUsage())
	}
	_, err = instance.StageDeclaration(files, distribution.ID(kind, name), spec)
	return err
}

func (t form) updatePolicy(ctx context.Context, files resources.Files, c instance.Config, name string, applications []string) error {
	p := updaterapi.UpdatePolicy{Applications: applications}
	var err error
	p.Track.Semver, err = t.ask(ctx, "Stable versions (patch, minor, stable or constraint, blank to follow an OCI tag)")
	if err != nil {
		return err
	}
	if p.Track.Semver == "" {
		p.Track.Tag, err = t.ask(ctx, "OCI tag")
		if err != nil {
			return err
		}
	}
	p.Interval, err = t.askDefault(ctx, "Check interval", "12h")
	if err != nil {
		return err
	}
	p.Mode, err = t.askDefault(ctx, "Mode (Notify or Automatic)", "Notify")
	if err != nil {
		return err
	}
	if _, err := instance.StageDeclaration(files, distribution.ID("UpdatePolicy", name), p); err != nil {
		return err
	}
	if p.Mode == "Automatic" && slices.Contains(applications, coreapi.PlatformName) {
		return t.platformDelegation(ctx, files, c.Cluster)
	}
	return nil
}

func (t form) platformDelegation(ctx context.Context, files resources.Files, cluster instance.Cluster) error {
	patch := map[string]any{}
	if !cluster.Updater.Platform {
		yes, err := t.optIn(ctx, "Allow the updater to publish Chomage pins to Git (Cluster.spec.updater.platform)?")
		if err != nil {
			return err
		}
		if yes {
			patch["updater"] = map[string]any{"platform": true}
		} else {
			fmt.Fprintln(t.Out, "Automatic publication will stay blocked until the updater has this grant.")
		}
	}
	if !cluster.Operator.SelfUpdate {
		yes, err := t.optIn(ctx, "Allow the operator to deploy any Chomage pin committed to Git (Cluster.spec.operator.selfUpdate)?")
		if err != nil {
			return err
		}
		if yes {
			patch["operator"] = map[string]any{"selfUpdate": true}
		} else {
			fmt.Fprintln(t.Out, "Run chomage to deploy each new platform pin.")
		}
	}
	if len(patch) == 0 {
		return nil
	}
	fmt.Fprintln(t.Out, "After publishing, run chomage to apply the new grants.")
	return instance.Stage(files, transactions.Operation{Op: "patch", Group: coreapi.Group, Kind: "Cluster", Name: cluster.Name, Patch: patch})
}

func (t form) kubernetesAccess(ctx context.Context) (coreapi.KubernetesAccess, error) {
	role, err := t.ask(ctx, "Cluster role (view for read access, cluster-admin for full control, blank for namespaced rules)")
	a := coreapi.KubernetesAccess{ClusterRole: role}
	if err != nil || role != "" {
		return a, err
	}
	split := func(value string) []string {
		parts := strings.Split(value, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return parts
	}
	for {
		ns, err := t.ask(ctx, "Workload namespaces (comma-separated, blank to finish after the first rule)")
		if err != nil || ns == "" {
			return a, err
		}
		group, err := t.askDefault(ctx, "API group (core, apps or batch)", "core")
		if err != nil {
			return a, err
		}
		if group == "core" {
			group = ""
		}
		choices := coreapi.KubernetesResources(group)
		if len(choices) == 0 {
			return a, errors.New("expected core, apps or batch")
		}
		resources, err := t.ask(ctx, "Resources ("+strings.Join(choices, ", ")+")")
		if err != nil {
			return a, err
		}
		verbs, err := t.askDefault(ctx, "Verbs (get, list, watch or get, patch, update for scale)", "get")
		if err != nil {
			return a, err
		}
		a.Rules = append(a.Rules, coreapi.KubernetesRule{
			Namespaces: split(ns), APIGroups: []string{group}, Resources: split(resources), Verbs: split(verbs),
		})
	}
}
