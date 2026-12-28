package talos_test

import (
	"bytes"
	"testing"

	"github.com/theking90000/chomage/packages/talos"
)

func TestBuild(t *testing.T) {
	host := []byte("apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: beacon\n")
	clock := []byte("apiVersion: v1alpha1\nkind: TimeSyncConfig\nenabled: true\n")
	data, err := talos.Build(host, clock)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("hostname: beacon")) || !bytes.Contains(data, []byte("kind: TimeSyncConfig")) {
		t.Fatal("lost a native document")
	}
	if _, err := talos.Build(host, host); err == nil {
		t.Fatal("accepted duplicate hostname declarations")
	}
	if err := talos.Validate([]byte("apiVersion: v1alpha1\nkind: HostnameConfig\n")); err == nil {
		t.Fatal("accepted a hostname document without a hostname or generation method")
	}
}
