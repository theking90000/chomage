package talosconfig

import (
	"crypto/sha256"
	"strconv"
	"strings"
	"testing"
)

const digestRoot = "version: v1alpha1\nmachine: {type: worker}\ncluster: {}\n"
const digestLink = "---\napiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\nup: true\nmtu: 1420\n"

func TestConfigDigestCanonical(t *testing.T) {
	raw := digestRoot + digestLink
	expected := sha256.Sum256([]byte("{\"\":{\"cluster\":{},\"machine\":{\"type\":\"worker\"},\"version\":\"v1alpha1\"}," +
		"\"LinkConfig/eth0\":{\"apiVersion\":\"v1alpha1\",\"kind\":\"LinkConfig\",\"mtu\":1420,\"name\":\"eth0\",\"up\":true}}"))
	reordered := "# comment\n---\nmtu: 1420\nup: true\nname: 'eth0'\nkind: LinkConfig\napiVersion: v1alpha1\n" +
		"---\ncluster: {}\nmachine:\n  type: \"worker\"  # ignored\nversion: v1alpha1\n"
	for _, equivalent := range []string{raw, reordered, strings.ReplaceAll(reordered, "\n", "\r\n"), raw + "# ending comment\n"} {
		got, err := ConfigDigest([]byte(equivalent))
		must(t, err)
		if got != expected {
			t.Fatal("presentation changed digest or canonical SHA-256 disagrees")
		}
	}
	seen := map[[32]byte]bool{expected: true}
	for _, changed := range []string{
		digestRoot, strings.Replace(raw, "true", "'true'", 1), strings.Replace(raw, "1420", "'1420'", 1),
		strings.Replace(raw, "true", "false", 1), strings.Replace(raw, "eth0", "eth1", 1),
		raw + "routes: [a, b]\n", raw + "routes: [b, a]\n", raw + "routes: []\n", raw + "routes: {}\n",
		raw + strings.Replace(digestLink, "eth0", "eth1", 1),
	} {
		got, err := ConfigDigest([]byte(changed))
		must(t, err)
		if seen[got] {
			t.Fatal("different configuration values or types collided")
		}
		seen[got] = true
	}
}

func TestConfigDigestRefusesAmbiguousStreams(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":                   "",
		"no root":                 digestLink,
		"duplicate root":          digestRoot + "---\n" + digestRoot,
		"duplicate document":      digestRoot + digestLink + digestLink,
		"duplicate anonymous":     digestRoot + strings.Repeat("---\nkind: HostnameConfig\napiVersion: v1alpha1\n", 2),
		"duplicate field":         digestRoot + digestLink + "\"mtu\": 1234\n",
		"duplicate nested field":  digestRoot + "x: [{key: value, key: other}]\n",
		"malformed":               digestRoot + "---\n[",
		"empty trailing document": digestRoot + "---\n# comment\n",
		"end marker":              digestRoot + "...\n...\n",
		"NUL trailer":             digestRoot + "\x00" + marker,
		"invalid UTF8":            digestRoot + "# \xff",
		"hidden BOM":              digestRoot + "\ufeff" + digestLink,
		"old mac newlines":        strings.ReplaceAll(digestRoot, "\n", "\r"),
		"directive":               "%YAML 1.1\n---\n" + digestRoot,
		"oversized":               digestRoot + "#" + strings.Repeat("a", limit),
		"nested":                  digestRoot + "x: " + strings.Repeat("[", 33) + "0" + strings.Repeat("]", 33),
		"tag":                     digestRoot + "x: !!str value\n",
		"merge":                   digestRoot + "x: {<<: {a: b}}\n",
		"anchor":                  digestRoot + "x: &tag value\n",
		"alias":                   digestRoot + "x: &tag value\ny: *tag\n",
		"null":                    digestRoot + "x:\n",
		"float":                   digestRoot + "x: 1420.0\n",
		"octal":                   digestRoot + "x: 0123\n",
		"date":                    digestRoot + "x: 2026-01-01\n",
		"old boolean":             digestRoot + "x: on\n",
		"noncanonical bool":       digestRoot + "x: FALSE\n",
		"escaped NUL":             digestRoot + "x: \"\\0\"\n",
		"empty key":               digestRoot + "\"\": abc\n",
		"non-string key":          digestRoot + "12: abc\n",
		"sequence key":            digestRoot + "? [key]\n: value\n",
		"named root":              digestRoot + "name: ignored\n",
		"dual root":               digestRoot + "kind: LinkConfig\n",
		"incomplete root":         "version: v1alpha1\nmachine: {}\n",
		"invalid root type":       strings.Replace(digestRoot, "worker", "unknown", 1),
		"invalid apiVersion":      digestRoot + strings.Replace(digestLink, "v1alpha1", "v2", 1),
		"absent kind":             digestRoot + "---\napiVersion: v1alpha1\n",
		"composite kind":          digestRoot + "---\napiVersion: v1alpha1\nkind: LinkConfig/eth0\n",
		"wrong name type":         digestRoot + strings.Replace(digestLink, "eth0", "123", 1),
		"empty name":              digestRoot + strings.Replace(digestLink, "eth0", "''", 1),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ConfigDigest([]byte(raw))
			if err != errDigest || got != [32]byte{} {
				t.Fatal("ambiguous stream was accepted or error exposed input")
			}
		})
	}
}

func TestConfigDigestDocumentLimit(t *testing.T) {
	raw := digestRoot
	for i := range 95 {
		raw += strings.Replace(digestLink, "eth0", "eth"+strconv.Itoa(i), 1)
	}
	_, err := ConfigDigest([]byte(raw))
	must(t, err)
	if _, err := ConfigDigest([]byte(raw + strings.Replace(digestLink, "eth0", "eth95", 1))); err == nil {
		t.Fatal("document limit exceeded")
	}
}
