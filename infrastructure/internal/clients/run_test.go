package clients

import (
	"bytes"
	"strings"
	"testing"
)

func TestSealedClient(t *testing.T) {
	t.Setenv("CHOMAGE_TEST_AMBIENT", "untrusted")
	data := []byte("synthetic-profile")
	profile, err := Seal(data)
	if err != nil {
		t.Fatal(err)
	}
	defer profile.Close()
	if _, err = profile.Write([]byte("X")); err == nil {
		t.Fatal("mutable profile")
	}
	got := make([]byte, len(data))
	if _, err = profile.ReadAt(got, 0); err != nil || !bytes.Equal(got, data) {
		t.Fatal("invalid sealed credential")
	}
}

func TestResourceStream(t *testing.T) {
	const record = `{"node":"192.0.2.1","metadata":{"id":"a","type":"test","namespace":"config","phase":"running"},"spec":"good"}`
	parse := func(b string) (map[string]string, bool) {
		return Resources[string]([]byte(b), "192.0.2.1", "config", "test")
	}
	if r, ok := parse(record); !ok || r["a"] != "good" {
		t.Fatal("rejected valid stream")
	}
	for _, input := range []string{record + record, record + "broken", strings.Replace(record, "good", "bad\xff", 1), strings.Replace(record, `"id":`, `"ID":"foo","id":`, 1), strings.Replace(record, "running", "stopped", 1), strings.Replace(record, "192.0.2.1", "192.0.2.2", 1), strings.Replace(record, `"good"`, "null", 1)} {
		if r, ok := parse(input); ok || r != nil {
			t.Fatal("accepted ambiguous or foreign resource")
		}
	}
}
