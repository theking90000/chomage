package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestChartScopeOnEveryGrant(t *testing.T) {
	for _, source := range []string{"", "https://charts.example.org/chomage", oci} {
		t.Run(source, func(t *testing.T) {
			c := demo(t)
			c.Charts = source
			if source == "" {
				c.Applications = nil
			}
			for _, persistent := range []bool{false, true} {
				dir, g := policyFiles(t, c, persistent)
				a, err := loadApproval(c, dir)
				must(t, err)
				defer a.close()
				if !persistent {
					if a.valid(c) == nil {
						t.Fatal("ungranted write")
					}
					a, err = a.authorizedOnce(c)
					must(t, err)
				}
				must(t, a.valid(c))
				if a.grant.Charts != source {
					t.Fatal("scope missing")
				}
				for _, other := range []string{"", "https://other.example.org/charts", "oci://other.example.org/chomage", source + "/"} {
					if other == source {
						continue
					}
					changed := c
					changed.Charts = other
					if other == "" {
						changed.Applications = nil
					}
					if a.valid(changed) == nil || g.check(changed, time.Now()) == nil {
						t.Fatal("granted unreviewed chart scope", other)
					}
				}
				if source != "" {
					g.Charts = ""
					if g.check(c, time.Now()) == nil {
						t.Fatal("core policy authorized first chart")
					}
				}
			}
		})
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

func TestAmbiguousOrRevokedPolicy(t *testing.T) {
	c := demo(t)
	dir, g := policyFiles(t, c, true)
	raw := string(encode(t, g))
	for _, input := range []string{
		strings.Replace(raw, `"charts":`, `"charts":"oci://other.example.org","charts":`, 1),
		strings.Replace(raw, `"charts":`, `"Charts":`, 1),
		strings.Replace(raw, `"charts":`, `"unknown":`, 1),
		strings.Replace(raw, `"charts":`, `"charts":null,"other":`, 1),
		strings.Replace(raw, `"`+c.Charts+`"`, "null", 1),
		raw + raw, raw[:len(raw)-1],
	} {
		if decodeGrant([]byte(input), new(Grant)) {
			t.Fatal("ambiguous policy decoded")
		}
	}
	g.Charts = ""
	must(t, os.WriteFile(filepath.Join(dir, "delivery.json"), encode(t, g), 0600))
	if a, err := loadApproval(c, dir); err == nil {
		a.close()
		t.Fatal("old policy authorized chart additions")
	}
	for _, file := range []string{"flux", "known_hosts", "delivery.json"} {
		k, _ := fixture(t, "core", false, oci)
		a, err := k.approval.authorizedOnce(k.config)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(a.configDir, file), []byte(marker), 0600))
		if err := a.valid(k.config); err == nil || strings.Contains(err.Error(), marker) {
			t.Fatal("approval survived file change", file)
		}
	}
}

func TestExpandedRoleAlwaysRequiresIndependentApproval(t *testing.T) {
	for _, persistent := range []bool{false, true} {
		k, f := fixture(t, "core", persistent, oci)
		changes, err := k.inspectAll(t.Context(), k.desired())
		must(t, err)
		if len(changes) != 5 || !changes[4].upgrade {
			t.Fatal("missing separate upgrade")
		}
		if err = k.authorize(false, changes, nil, nil); err == nil {
			t.Fatal("unattended upgrade")
		}
		calls := 0
		refuse := func(c intent.Config, revision string, ops []string) bool {
			calls++
			if c.Charts != oci || revision != oid {
				t.Fatal("unbound challenge")
			}
			detail := strings.Join(ops, " ")
			if strings.Contains(detail, "extend Role") {
				if !strings.Contains(detail, oci) || !strings.Contains(detail, "helmreleases.helm.toolkit.fluxcd.io") || !strings.Contains(detail, "Secrets") {
					t.Fatal("incomplete scope")
				}
				return false
			}
			return true
		}
		if err := k.authorize(false, changes, []string{"normal"}, refuse); err == nil || len(f.writes) != 0 || k.approval.upgrade != nil {
			t.Fatal("refusal ignored")
		}
		if persistent && calls != 1 || !persistent && calls != 2 {
			t.Fatal("confirmation was not separate")
		}
		if persistent && !errors.Is(k.apply(t.Context(), changes[4]), errRole) {
			t.Fatal("standing grant expanded RBAC")
		}
	}
}
