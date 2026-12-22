package declarations

import (
	"errors"
	"fmt"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
)

// Machine distinguishes omitted discovery inputs from explicitly empty values.
// Only an offline fixture can carry the role directly on the Machine.
func Machine(r resources.Location, managed bool) (coreapi.Machine, error) {
	name := r.Doc.Metadata.Name
	if r.HasSpecField("address") {
		return coreapi.Machine{}, fmt.Errorf("Machine %s specifies spec.address, move the Debian SSH target to spec.provisioning.address or omit it for an installed host", name)
	}
	var m coreapi.Machine
	if err := r.Decode(&m); err != nil {
		return coreapi.Machine{}, err
	}
	if managed && r.HasSpecField("role") {
		return coreapi.Machine{}, fmt.Errorf("Machine %s specifies a role, move it to ClusterMember", name)
	}
	if m.NeedsDiscovery() && r.HasSpecField("identity") {
		return coreapi.Machine{}, errors.New("omit identity for discovery or supply every hardware pin")
	}
	return m, nil
}

// Application checks fields whose absence has a different meaning from an
// explicit empty string.
func Application(r resources.Location) (coreapi.Application, error) {
	name := r.Doc.Metadata.Name
	var a coreapi.Application
	if err := r.Decode(&a); err != nil {
		return coreapi.Application{}, err
	}
	if a.Digest == "" && r.HasSpecField("digest") {
		return coreapi.Application{}, fmt.Errorf("%s %s, spec.digest cannot be empty", r.Doc.Kind, name)
	}
	if a.Namespace == "" && r.HasSpecField("namespace") {
		return coreapi.Application{}, fmt.Errorf("Application %s, omit spec.namespace to use the default", name)
	}
	return a, nil
}
