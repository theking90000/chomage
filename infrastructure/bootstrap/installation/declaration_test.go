package installation

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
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

// Put the documented resource in an arbitrary stream with a neighbor on
// each side. Use the same verified Git commit path the installer uses.
func declare(t *testing.T, d *drill, extra string) (prefix, suffix []byte) {
	t.Helper()
	j := d.git
	f, err := intent.ReadFiles(j.checkout.Directory())
	must(t, err)
	prefix = []byte("apiVersion: chomage.dev/v1\nkind: Application\nmetadata: {name: preceding}\nspec: {package: http, version: 1.0.0}\n---\n")
	suffix = []byte("---\napiVersion: chomage.dev/v1\nkind: Application\nmetadata: {name: following}\nspec: {package: http, version: 1.0.0}\n")
	cluster := d.current.ClusterResource()
	cluster.Charts = "oci://registry.example.invalid/charts"
	must(t, f.Put("Cluster", d.current.Cluster.Name, "", cluster))
	f[declaredPath] = bytes.Join([][]byte{prefix, declaration(t, extra), suffix}, nil)
	j.checkout, err = j.checkout.Checkpoint(t.Context(), d.current, f, "Request a control plane")
	must(t, err)
	d.current, err = f.Draft()
	must(t, err)
	d.remote.head = j.checkout.Revision()
	return prefix, suffix
}

func TestDocumentedMachineFromCommittedStream(t *testing.T) {
	for _, extra := range []string{"", "  provisioning: {user: debian, port: 22}\n  arch: amd64\n  firmware: bios\n"} {
		d := simulate(t)
		prefix, suffix := declare(t, d, extra)
		next, err := Next(d.current)
		if err != nil || !strings.Contains(next, "beacon") {
			t.Fatal(next, err)
		}
		sequence := []string{"provider", "enroll beacon", "boot beacon", "console", "erase beacon /dev/vda", "initialize synthetic", "bind synthetic"}
		if extra == "" {
			sequence = append([]string{""}, sequence...)
		}
		d.ui = answers(sequence...)
		var transcript bytes.Buffer
		d.ui.out = &transcript
		_, err = d.run(t.Context())
		must(t, err)
		d.checkResult(t, false)
		f, err := intent.ReadFiles(d.git.checkout.Directory())
		must(t, err)
		path, err := f.Lookup("Machine", "beacon")
		if err != nil || path != declaredPath || len(f) != 2 || !bytes.HasPrefix(f[path], prefix) || !bytes.HasSuffix(f[path], suffix) || !bytes.Contains(f[path], []byte("identity:")) {
			t.Fatal("displaced, duplicated or lost the resource or a neighbor", err)
		}
		if strings.Contains(transcript.String(), "First control plane name") || strings.Contains(transcript.String(), "Fresh Debian guest IPv4") || extra != "" && strings.Contains(transcript.String(), "Account with") {
			t.Fatal("asked for existing information")
		}
	}
}

func TestDeclaredMachineRetainsPinsAndRequiresApproval(t *testing.T) {
	for _, extra := range []string{"  arch: arm64\n", "  firmware: uefi\n", ""} {
		d := simulate(t)
		declare(t, d, extra)
		before := d.git.checkout.Revision()
		d.ui = answers("debian", "provider", "")
		_, err := d.run(t.Context())
		if extra != "" && !errors.Is(err, debian.ErrIdentity) || extra == "" && !errors.Is(err, errCancelled) || len(d.effects) != 0 || d.remote.writes != 0 || before != d.git.checkout.Revision() {
			t.Fatal("unreviewed or inconsistent machine changed state", err)
		}
	}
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
	pinned, err := intent.Load("../../../examples/chomage.yaml")
	must(t, err)
	got.Cluster.Trust = pinned.Cluster.Trust
	if got.Validate() == nil || got.ValidateCredentials() == nil {
		t.Fatal("missing identity accepted as an installed server")
	}
}
