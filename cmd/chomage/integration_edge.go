package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/applications/edge/topology"
	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Install separately so GitSync can discover the CRD before it sees an Edge.
func addEdge(w *wizard) error {
	key := id("packages", "Package", "edge")
	pkg, err := w.Get(key)
	w.stem = "edge"
	if errors.Is(err, editor.ErrNotFound) {
		fields, err := w.chart("edge")
		if err != nil {
			return err
		}
		fmt.Fprintln(w.out, "After the Edge CRD is installed, run chomage add edge again to declare members.")
		return w.add(key, fields)
	}
	if err != nil {
		return err
	}
	if pkg.Spec()["chart"] != "edge" {
		return errors.New("unexpected Package/edge chart")
	}
	name := w.ask("Edge name", "")
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("invalid Edge name")
	}
	var members []topology.Member
	for {
		m := topology.Member{Machine: w.ask("Machine (Kubernetes node name)", "")}
		switch w.ask("Select by interface, address or subnet", "interface") {
		case "interface":
			m.Interface = w.ask("Interface", "uplink0")
			m.Family = w.ask("Family", "IPv4")
		case "address":
			m.Address = w.ask("Address", "")
		case "subnet":
			m.Subnet = w.ask("Subnet", "")
		default:
			return errors.New("unknown Edge selector")
		}
		if w.err != nil {
			return w.err
		}
		if err := m.Validate(); err != nil {
			return err
		}
		members = append(members, m)
		if !w.yes("Add another member?", false) {
			break
		}
	}
	if err := validateMembers(members); err != nil {
		return err
	}
	return w.add(id("edge", "Edge", name), spec{"members": members})
}

func validateMembers(members []topology.Member) error {
	if members == nil {
		return errors.New("missing members")
	}
	if len(members) > 4096 {
		return errors.New("too many Edge members")
	}
	seen := map[string]bool{}
	for _, m := range members {
		if seen[m.Machine] {
			return fmt.Errorf("duplicate machine %s", m.Machine)
		}
		seen[m.Machine] = true
		if err := m.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func doctorEdge(w *wizard) error {
	all, err := w.List()
	if err != nil {
		return err
	}
	pkg, err := w.Get(id("packages", "Package", "edge"))
	if err != nil && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if err == nil && pkg.Spec()["chart"] != "edge" {
		return errors.New("unexpected Package/edge chart")
	}
	for _, r := range all {
		if r.ID() != id("edge", "Edge", r.ID().Name) {
			continue
		}
		if pkg == nil {
			return errors.New("missing Package/edge")
		}
		data, err := json.Marshal(r.Spec()["members"])
		if err != nil {
			return err
		}
		var members []topology.Member
		if err := json.Unmarshal(data, &members); err != nil {
			return err
		}
		if err := validateMembers(members); err != nil {
			return fmt.Errorf("Edge/%s: %w", r.ID().Name, err)
		}
	}
	return nil
}
