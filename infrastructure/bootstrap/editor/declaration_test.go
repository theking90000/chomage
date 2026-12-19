package editor

import (
	"bytes"
	"os"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

const declaredPath = "unstructured/anything #1.yaml"

func exampleYAML(t *testing.T, resource string) []byte {
	t.Helper()
	return sectionYAML(t, resource, "")
}

func sectionYAML(t *testing.T, resource, heading string) []byte {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/resources/" + resource + ".md")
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
	r := intent.Machine{Role: m.Role, Address: m.Address}
	if !r.MatchesDiscovery("beacon", m) {
		t.Fatal("matching candidate refused")
	}
	for _, edit := range []func(*intent.Machine){
		func(x *intent.Machine) { x.Address = "192.0.2.42" },
		func(x *intent.Machine) { x.Role = "worker" },
		func(x *intent.Machine) { x.Arch = "arm64" },
		func(x *intent.Machine) { x.Hostname = "other" },
		func(x *intent.Machine) { x.Firmware = "uefi" },
		func(x *intent.Machine) { x.Provisioning = &intent.Provisioning{User: "root"} },
		func(x *intent.Machine) { x.Provisioning = &intent.Provisioning{Port: 2222} },
		func(x *intent.Machine) { x.Identity = m.Identity },
	} {
		request := r
		edit(&request)
		if request.MatchesDiscovery("beacon", m) {
			t.Fatal("accepted changed declaration")
		}
	}
}

func TestRejectPartialMachinePins(t *testing.T) {
	c, _, _, _ := fixture(t)
	f, err := intent.Split(c)
	must(t, err)
	for _, extra := range []string{"  identity: {}\n", "  identity: {disk: /dev/vda}\n", "  provisioning: {user: admin}\n", "  provisioning: {link: ens3}\n", "  provisioning: {port: 65536}\n", "  provisioning: {hostKey: unsafe}\n", "  firmware: bios\n  arch: arm64\n"} {
		f[declaredPath] = declaration(t, extra)
		if _, e := f.Draft(); e == nil {
			t.Fatal("accepted partial or invalid machine", extra)
		}
	}
	f[declaredPath] = declaration(t, "")
	got, err := f.Draft()
	must(t, err)
	pinned, err := intent.Load("../../../tests/fixtures/offline/chomage.yaml")
	must(t, err)
	got.Cluster.Trust = pinned.Cluster.Trust
	if got.Validate() == nil || got.ValidateCredentials() == nil {
		t.Fatal("missing identity accepted as an installed server")
	}
}
