package clients

import (
	"strings"
	"testing"
)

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
