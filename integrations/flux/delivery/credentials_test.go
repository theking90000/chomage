package delivery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
)

func TestDeliveryScope(t *testing.T) {
	k, _ := fixture(t, "complete", true)
	must(t, k.checkScope())
	k.config.Registries["packages"] = coreapi.Registry{Repository: "other.example.org/charts"}
	if k.checkScope() == nil {
		t.Fatal("scope followed shared registry map")
	}
	must(t, k.bindScope())
	k.config.GitOps.Repository += "/another"
	if k.checkScope() == nil || k.checkSource(t.Context()) == nil {
		t.Fatal("scope followed shared pointer")
	}
	delete(k.config.Registries, "packages")
	if validScope(k.config) {
		t.Fatal("application without a registry")
	}
}

func TestDeliveryBindsEveryControlPlane(t *testing.T) {
	k, _ := fixture(t, "complete", false)
	machines := k.config.Machines
	east, west := machines["beacon"], machines["beacon"]
	east.Provisioning, west.Provisioning = nil, nil
	east.Hostname, east.Address = "east", "192.0.2.11"
	east.Identity.MAC, east.Identity.UUID = "02:00:00:00:00:11", "59e927e5-2450-46c9-8682-07af5d6e0fd9"
	west.Hostname, west.Address = "west", "192.0.2.12"
	west.Identity.MAC, west.Identity.UUID = "02:00:00:00:00:12", "59e927e5-2450-46c9-8682-07af5d6e0fda"
	machines["east"], machines["west"] = east, west
	if k.checkScope() == nil {
		t.Fatal("single-node session accepted a membership change")
	}
	must(t, k.bindScope())
	must(t, k.checkSource(t.Context()))

	east.Identity.UUID, west.Identity.UUID = west.Identity.UUID, east.Identity.UUID
	machines["east"], machines["west"] = east, west
	must(t, k.config.Validate())
	if k.checkScope() == nil {
		t.Fatal("accepted exchanged control plane identities")
	}
	west.Identity.UUID = ""
	machines["west"] = west
	if k.bindScope() == nil {
		t.Fatal("bound a control plane without a hardware UUID")
	}
}

func TestSessionCredentials(t *testing.T) {
	k, _ := fixture(t, "core", true)
	k.credentials.identity[0] ^= 1
	if k.checkScope() == nil {
		t.Fatal("accepted changed in-memory reader")
	}

	for _, file := range []string{"git-reader.pub", "known_hosts"} {
		k, _ := fixture(t, "core", true)
		a := k.credentials
		if _, err := lockCredentials(k.config, a.configDir, a.identity, a.knownHosts); err == nil {
			t.Fatal("concurrent delivery")
		}
		must(t, os.WriteFile(filepath.Join(a.configDir, file), []byte(marker), 0600))
		if err := k.checkScope(); err == nil || strings.Contains(err.Error(), marker) {
			t.Fatal("accepted changed credentials", file)
		}
		a.close()
		if _, err := lockCredentials(k.config, a.configDir, a.identity, a.knownHosts); err == nil {
			t.Fatal("accepted substituted credentials on entry", file)
		}
	}
}

func TestSessionRequiresExactSource(t *testing.T) {
	k, f := fixture(t, "core", true)
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	k.verifySource = nil
	if k.checkSource(t.Context()) == nil || k.apply(t.Context(), changes[0]) == nil {
		t.Fatal("files alone granted write authority")
	}
	k.verifySource = func(context.Context) error { return errors.New("main moved") }
	if k.checkSource(t.Context()) == nil || len(f.writes) != 0 {
		t.Fatal("accepted unverified Git revision")
	}
}

func TestExpandedRoleRechecksRemote(t *testing.T) {
	k, f, a := staged(t)
	k.verifySource = func(context.Context) error { return errors.New("main moved") }
	if k.apply(t.Context(), a) == nil || len(f.writes) != 0 {
		t.Fatal("expanded access after remote change")
	}
}
