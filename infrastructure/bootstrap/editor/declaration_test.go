package editor

import (
	"bytes"
	"os"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

const declaredPath = "unstructured/anything #1.yaml"

func exampleYAML(t *testing.T, resource string) []byte {
	t.Helper()
	return sectionYAML(t, resource, "")
}

func sectionYAML(t *testing.T, resource, heading string) []byte {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/resources/core/" + resource + ".md")
	must(t, err)
	if heading != "" {
		_, after, ok := bytes.Cut(doc, []byte("## "+heading+"\n"))
		if !ok {
			t.Fatalf("missing section in %s", resource)
		}
		doc = after
	}
	_, rest, start := bytes.Cut(doc, []byte("```yaml\n"))
	body, _, end := bytes.Cut(rest, []byte("\n```"))
	if !start || !end {
		t.Fatalf("missing YAML example in %s.md", resource)
	}
	return append(body, '\n')
}

func declaration(t *testing.T, extra string) []byte {
	t.Helper()
	return append(exampleYAML(t, "machine"), extra...)
}

func TestMachineCannotLoseRecordedIdentity(t *testing.T) {
	m := machine(t)
	r := coreapi.Machine{Role: m.Role, Provisioning: &coreapi.Provisioning{Address: m.Address}}
	if !r.MatchesDiscovery("beacon", m) {
		t.Fatal("matching candidate refused")
	}
	for _, edit := range []func(*coreapi.Machine){
		func(x *coreapi.Machine) { x.Provisioning = &coreapi.Provisioning{Address: "192.0.2.42"} },
		func(x *coreapi.Machine) { x.Role = "worker" },
		func(x *coreapi.Machine) { x.Arch = "arm64" },
		func(x *coreapi.Machine) { x.Hostname = "other" },
		func(x *coreapi.Machine) { x.Firmware = "uefi" },
		func(x *coreapi.Machine) { x.Provisioning = &coreapi.Provisioning{User: "root"} },
		func(x *coreapi.Machine) { x.Provisioning = &coreapi.Provisioning{Port: 2222} },
		func(x *coreapi.Machine) { x.Identity.UUID = "59e927e5-2450-46c9-8682-07af5d6e0fd9" },
	} {
		request := r
		edit(&request)
		if request.MatchesDiscovery("beacon", m) {
			t.Fatal("accepted changed declaration")
		}
	}
}

func TestOptionalMachineProvisioning(t *testing.T) {
	c, _, _, _ := fixture(t)
	f, err := instance.Split(c)
	must(t, err)
	for _, spec := range []string{"{}", "{provisioning: {address: 192.0.2.10}}"} {
		f[declaredPath] = []byte("apiVersion: chomage.dev/v1\nkind: Machine\nmetadata: {name: beacon}\nspec: " + spec + "\n")
		got, err := instance.Draft(f)
		must(t, err)
		m := got.Machines["beacon"]
		if m.Address != "" || (m.Provisioning == nil) != (spec == "{}") {
			t.Fatal("declared an observed address or changed provisioning intent")
		}
	}
	for _, spec := range []string{"{address: 192.0.2.10}", "{provisioning: {}}", "{provisioning: {user: debian}}"} {
		f[declaredPath] = []byte("apiVersion: chomage.dev/v1\nkind: Machine\nmetadata: {name: beacon}\nspec: " + spec + "\n")
		if _, err := instance.Draft(f); err == nil {
			t.Fatal("accepted invalid provisioning", spec)
		}
	}
}

func TestRejectPartialMachinePins(t *testing.T) {
	c, _, _, _ := fixture(t)
	f, err := instance.Split(c)
	must(t, err)
	for _, extra := range []string{"  identity: {}\n", "  identity: {disk: /dev/vda}\n", "    user: admin\n", "    link: ens3\n", "    port: 65536\n", "    hostKey: unsafe\n", "  firmware: bios\n  arch: arm64\n"} {
		f[declaredPath] = declaration(t, extra)
		if _, e := instance.Draft(f); e == nil {
			t.Fatal("accepted partial or invalid machine", extra)
		}
	}
	f[declaredPath] = declaration(t, "")
	got, err := instance.Draft(f)
	must(t, err)
	pinned, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	must(t, err)
	got.Cluster.Trust = pinned.Cluster.Trust
	if got.Validate() == nil || got.ValidateCredentials() == nil {
		t.Fatal("missing identity accepted as an installed server")
	}
}
