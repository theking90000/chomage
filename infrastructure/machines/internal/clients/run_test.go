package clients

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestPrivateCommand(t *testing.T) {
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
	cmd := Command{Path: "/bin/sh", Profile: profile, OutputLimit: 32, DiagnosticLimit: 8}
	out, diag, err := cmd.Run(t.Context(), []byte("input"), "-c", `test -z "$CHOMAGE_TEST_AMBIENT" && cat /proc/self/fd/3 && cat && printf ok >&2`)
	if err != nil || !bytes.Equal(out, append(data, []byte("input")...)) || string(diag) != "ok" {
		t.Fatal("unexpected file descriptor, environment or stream", err)
	}
	for _, code := range []string{"printf SECRET; exit 1", "printf '%80s' SECRET", "printf '%10s' SECRET >&2"} {
		out, diag, err := cmd.Run(t.Context(), nil, "-c", code)
		if err == nil || out != nil || diag != nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatal("returned untrusted diagnostics")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := cmd.Run(ctx, nil, "-c", "exit 0"); err == nil {
		t.Fatal("ignored cancellation")
	}
	c := capture{limit: 4}
	if n, err := c.Write([]byte("test")); n != 4 || err != nil {
		t.Fatal("limit")
	}
	if n, err := c.Write([]byte("overflow")); n != 0 || err == nil || c.data.Len() != 4 {
		t.Fatal("capture overflow")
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
