package catalog

import (
	"os"
	"strings"
	"testing"
)

func TestDefinitions(t *testing.T) {
	raw, err := os.ReadFile("../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	crd := string(raw)
	for name, conflict := range map[string]string{
		"duplicate":       crd,
		"kind conflict":   strings.ReplaceAll(crd, "httpmessages", "othermessages"),
		"plural conflict": strings.Replace(crd, "kind: HTTPMessage", "kind: AnotherMessage", 1),
	} {
		if got, err := New(map[string][]byte{"first": raw, "second": []byte(conflict)}); err == nil || got != nil {
			t.Errorf("accepted %s", name)
		}
	}
	for name, bad := range map[string]string{
		"mixed stream":   crd + "---\n" + crd,
		"wrong scope":    strings.Replace(crd, "Namespaced", "Cluster", 1),
		"wrong name":     strings.Replace(crd, "httpmessages.", "unrelated.", 1),
		"unserved":       strings.Replace(crd, "served: true", "served: false", 1),
		"conversion":     strings.Replace(crd, "  group:", "  conversion: {strategy: Webhook}\n  group:", 1),
		"optional spec":  strings.Replace(crd, "required: [spec]", "", 1),
		"missing schema": strings.Replace(crd, "openAPIV3Schema:", "missing:", 1),
		"nonstructural":  strings.Replace(crd, "type: boolean", "description: missing type", 1),
		"case mismatch":  strings.Replace(crd, "  group:", "  Group:", 1),
	} {
		if got, err := New(map[string][]byte{"invalid": []byte(bad)}); err == nil || got != nil {
			t.Errorf("accepted %s", name)
		}
	}
	// Identical kinds in unrelated groups remain distinct. File order is irrelevant.
	other := []byte(strings.ReplaceAll(crd, "http.example.org", "other.example.org"))
	c, err := New(map[string][]byte{"first": other, "second": raw})
	if err != nil {
		t.Fatal(err)
	}
	kinds := c.Kinds()
	if len(kinds) != 2 || kinds[0].Group != "http.example.org" || kinds[1].Group != "other.example.org" {
		t.Fatal(kinds)
	}
	if c.UniqueKind("HTTPMessage") != (ResourceKind{}) {
		t.Fatal("resolved an ambiguous kind without a group")
	}
	kinds[0].Kind = "wrong"
	if c.Kinds()[0].Kind != "HTTPMessage" {
		t.Fatal("caller mutated the catalog")
	}
}
