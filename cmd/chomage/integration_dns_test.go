package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestDNSIntegration(t *testing.T) {
	repo(t)
	_, err := git(nil, "init", "-b", "main")
	check(t, err)
	initial := fmt.Sprintf(`apiVersion: packages.chomage.dev/v1
kind: Repository
metadata: {name: official}
spec: {url: %q}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: example-dns}
spec: {encrypted: ZmFrZQ==}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: another-dns}
spec: {encrypted: ZmFrZQ==}
`, testRegistry(t))
	check(t, os.WriteFile("repo.yaml", []byte(initial), 0600))
	_, err = git(nil, "add", "repo.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Repository")
	check(t, err)
	invoke(t, "add dns", "1", "", "main", "n")
	invoke(t, "add dns", "2", "", "main", "y")
	invoke(t, "add dns", "3", "domain", "example.com", "ovh", "example-dns", "y")
	s := invoke(t, "add dns", "4", "binding", "verification", "example.com", "txt", "verify", "y")
	check(t, doctorDNS(&wizard{Session: s}))
	_, err = s.Get(id("dns", "DNSBinding", "verification"))
	check(t, err)
	for input, want := range map[string]string{
		"domain\nexample.org\novh\n\nexample-dns\n":         "already exists",
		"binding\nverification\nexample.com\ntxt\nverify\n": "already exists",
		"binding\nother\nexample.org\ntxt\nverify\n":        "no Domain",
		"domain\nexample.org\novh\nunknown\n":               "check Credential/unknown",
	} {
		var out bytes.Buffer
		if err := run("add dns", strings.NewReader(input), &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err, out.String())
		}
	}
	s = invoke(t, "add dns", "5", "domain", "example.org", "ovh", "another-dns", "y")
	check(t, doctorDNS(&wizard{Session: s}))
	check(t, s.Delete(id("credentials", "Credential", "another-dns")))
	if err := doctorDNS(&wizard{Session: s}); err == nil || !strings.Contains(err.Error(), "Domain/example.org: check Credential/another-dns") {
		t.Fatal("missing Domain credential was not diagnosed", err)
	}
}

func TestDNSCredentialWizard(t *testing.T) {
	repo(t)
	const pass = "test-password"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	const token = "test-password-cloudflare"
	registry := testRegistry(t)
	installed := invoke(t, "add dns", "3", "", registry, "main", "y")
	check(t, doctorDNS(&wizard{Session: installed}))
	key := id("packages", "Package", "dns")
	before, err := installed.Get(key)
	check(t, err)
	if _, ok := before.Spec()["values"]; ok {
		t.Fatal("installation should only select the chart")
	}
	create := []string{"domain", "example.com", "cloudflare", "", "first", "y", pass, token}
	invoke(t, "add dns", "3", append(create, "n")...)
	invoke(t, "add dns", "4", append(create, "y")...)
	const secret = "test-password+abc=="
	s := invoke(t, "add dns", "5", "domain", "example.org", "aws", "", "second", "y", pass,
		"export AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY="+secret, `AWS_REGION: "us-east-1"`, "", "y")
	check(t, doctorDNS(&wizard{Session: s}))
	pkg, err := s.Get(key)
	check(t, err)
	if !reflect.DeepEqual(before.Spec(), pkg.Spec()) {
		t.Fatal("adding domains changed Package/dns")
	}
	w := wizard{Session: s, in: bufio.NewReader(strings.NewReader(pass + "\n")), out: io.Discard}
	check(t, w.unlock())
	check(t, w.loadOperatorKey("prod"))
	for name, want := range map[string]map[string]string{
		"first":  {"CF_API_TOKEN": token},
		"second": {"AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": secret, "AWS_REGION": "us-east-1"},
	} {
		raw, err := w.decrypt(name, w.op)
		check(t, err)
		personal, err := w.decrypt(name, w.personal)
		check(t, err)
		var got map[string]string
		if !bytes.Equal(raw, personal) || yaml.UnmarshalStrict(raw, &got) != nil || !maps.Equal(got, want) {
			t.Fatal("unexpected credential payload")
		}
	}
	files, err := git(nil, "log", "-p", "--all")
	check(t, err)
	if strings.Contains(files, "test-password") {
		t.Fatal("found plaintext in checkout")
	}
}

func TestDNSAuthRejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"\n", "secret\n\n", "KEY=secret\nKEY=other\n\n", "LD_PRELOAD=secret\n\n", "KEY='secret\n\n", "KEY=secret\n"} {
		var out bytes.Buffer
		w := wizard{in: bufio.NewReader(strings.NewReader(input)), out: &out}
		data, err := dnsAuth(&w, "ovh")
		if err == nil || data != nil || strings.Contains(out.String()+err.Error(), "secret") {
			t.Fatal("expected a safe validation error")
		}
	}
}

func TestDNSAuthFields(t *testing.T) {
	for provider, input := range map[string]string{
		"aws":        "\nid\nsecret\nus-east-1\n\n",
		"ovh":        "\novh-eu\nkey\nsecret\nconsumer\n",
		"cloudflare": "\nCF_API_TOKEN=secret\n\n",
	} {
		var out bytes.Buffer
		w := wizard{in: bufio.NewReader(strings.NewReader(input)), out: &out}
		data, err := dnsAuth(&w, provider)
		check(t, err)
		var env map[string]string
		check(t, yaml.UnmarshalStrict(data, &env))
		key := map[string]string{"aws": "AWS_SECRET_ACCESS_KEY", "ovh": "OVH_APPLICATION_SECRET", "cloudflare": "CF_API_TOKEN"}[provider]
		if env[key] != "secret" || strings.Contains(out.String(), "secret") {
			t.Fatal("unexpected auth fields for", provider)
		}
	}
}
