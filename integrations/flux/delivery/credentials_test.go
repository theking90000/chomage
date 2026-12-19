package delivery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeliveryScope(t *testing.T) {
	for _, source := range []string{"", "https://charts.example.org/chomage", oci} {
		k, _ := fixture(t, "complete", source)
		must(t, k.checkScope())
		for _, other := range []string{"", "https://other.example.org/charts", "oci://other.example.org/chomage", source + "/"} {
			if other == source {
				continue
			}
			changed := *k
			changed.config.Charts = other
			if other == "" {
				changed.config.Applications = nil
			}
			if changed.checkScope() == nil {
				t.Fatal("unverified chart scope", other)
			}
		}
		k.config.GitOps.WorkloadNamespace = "another"
		if k.checkScope() == nil || k.checkSource(t.Context()) == nil {
			t.Fatal("scope followed shared pointer")
		}
	}
	c := demo(t)
	c.Charts = ""
	if validScope(c) {
		t.Fatal("application without a chart source")
	}
	for _, bad := range []string{"https://user:SECRET@charts.example.org", "HTTPS://charts.example.org", "https://CHARTS.example.org", "https://charts.example.org:/", "oci://a.invalid/%20", "http://insecure.example.org", "oci://charts.example.org/charts?key=SECRET"} {
		c.Charts = bad
		if validScope(c) {
			t.Fatal("invalid source accepted")
		}
	}
}

func TestSessionCredentials(t *testing.T) {
	for _, file := range []string{"git-reader", "known_hosts"} {
		k, _ := fixture(t, "core", oci)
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
	k, f := fixture(t, "core", oci)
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
