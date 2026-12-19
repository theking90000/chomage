package installation

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/commission"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

const (
	debianID    = "78591401-c5b9-453b-a553-186dc2b343a5"
	installedID = "78591403-c5b9-453b-a553-186dc2b343a5"
	systemUID   = "78591404-c5b9-453b-a553-186dc2b343a5"
)

func TestExistingMachineHasNoPromptOrWrite(t *testing.T) {
	c, err := intent.Load("../../../examples/chomage.yaml")
	must(t, err)
	c.GitOps = &intent.GitOps{Repository: "ssh://git@github.com/synthetic/example.git", SyncNamespace: intent.DefaultSync, WorkloadNamespace: intent.DefaultWorkloads, Branch: "main"}
	if c.DeliveryPrerequisites() == nil {
		t.Fatal("accepted a platform without the Application controller")
	}
	c.Charts = "oci://registry.example.org/chomage/charts"
	c.Registry = "packages"
	c.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	c.Applications = map[string]intent.Application{}
	app := intent.DefaultPlatform()
	app.Values = map[string]any{"image": map[string]any{}}
	c.Applications[intent.PlatformName] = app
	image := app.Values["image"].(map[string]any)
	for _, enabled := range []bool{false, true} {
		c.Cluster.Operator.SelfUpdate = enabled
		image["digest"] = "sha256:" + strings.Repeat("b", 64)
		must(t, c.DeliveryPrerequisites())
		image["digest"] = "latest"
		if c.DeliveryPrerequisites() == nil {
			t.Fatal("accepted a mutable operator image")
		}
	}
	c.Cluster.Operator.SelfUpdate = false
	c.Applications[intent.PlatformName] = intent.DefaultPlatform()
	m := machine(t)
	c.Cluster.Trust.SystemUID = ""
	c.Machines = map[string]intent.Machine{"beacon": {Role: m.Role, Address: m.Address}}
	i := installer{desired: c}
	i.ops.machine = func(context.Context, intent.Config, string, string) (intent.Machine, error) { return m, nil }
	i.ops.membership = func(context.Context, intent.Config, string) (observe.Membership, error) {
		return observe.Membership{UID: systemUID, Nodes: map[string]string{"beacon": m.Identity.UUID}}, nil
	}
	got, err := i.run(t.Context())
	must(t, err)
	if got.Cluster.Trust.SystemUID != systemUID || c.Cluster.Trust.SystemUID != "" || !c.Machines["beacon"].NeedsDiscovery() {
		t.Fatal("observation changed intent")
	}
	i.ops.machine = func(context.Context, intent.Config, string, string) (intent.Machine, error) {
		return intent.Machine{}, observe.ErrTalosUnavailable
	}
	if _, err := i.run(t.Context()); err == nil {
		t.Fatal("treated a registered machine as fresh Debian")
	}
	i.ops.machine = func(context.Context, intent.Config, string, string) (intent.Machine, error) { return m, nil }
	i.ops.membership = func(context.Context, intent.Config, string) (observe.Membership, error) {
		return observe.Membership{}, observe.ErrKubernetesUnavailable
	}
	i.ops.check = func(context.Context, intent.Config, string) (proof, error) { return proof{}, commission.ErrUnsafe }
	if _, err = i.run(t.Context()); !errors.Is(err, commission.ErrUnsafe) {
		t.Fatal("missing Kubernetes API authorized etcd initialization")
	}
}

func TestWipeRequiresExplicitConsent(t *testing.T) {
	m := machine(t)
	for _, answer := range []string{"", "no", "garbage", "y", "yes"} {
		var out bytes.Buffer
		ui := answers(answer)
		ui.out = &out
		i := installer{ui: ui}
		err := i.wipe(t.Context(), "beacon", m)
		if (err == nil) != (answer == "yes" || answer == "y") || !strings.Contains(out.String(), m.Identity.Disk) || !strings.Contains(out.String(), m.Address) || !strings.Contains(out.String(), "SHA256:") {
			t.Fatal("incorrect wipe approval", err)
		}
	}
}

func TestExistingEtcdOnlyWaitsForKubernetes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := installer{}
		checks := 0
		i.ops.check = func(context.Context, intent.Config, string) (proof, error) {
			checks++
			if checks == 1 {
				return proof{}, commission.ErrPending
			}
			return proof{}, commission.ErrEtcdActive
		}
		i.ops.ready = func(context.Context, intent.Config, string) (string, error) { return systemUID, nil }
		i.ops.membership = func(context.Context, intent.Config, string) (observe.Membership, error) {
			return observe.Membership{UID: systemUID}, nil
		}
		got, err := i.commission(t.Context(), intent.Config{}, false)
		if err != nil || got.UID != systemUID || checks != 2 {
			t.Fatal("expected readiness without a bootstrap proof", err)
		}
	})
}

func TestRemoteDispatchRequiresCurrentGitOnce(t *testing.T) {
	n := 0
	i := installer{verify: func(context.Context) error { n++; return errRevision }}
	check := i.once()
	if !errors.Is(check(t.Context()), errRevision) || !errors.Is(check(t.Context()), errRevision) || n != 1 {
		t.Fatal("replayed a stale operation")
	}
}
