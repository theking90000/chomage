package embedded

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/extensions"
	"go.yaml.in/yaml/v4"
)

func TestInspectionMetadata(t *testing.T) {
	evidence := []byte{0, 1, 2, 255}
	tail, err := Build(t.Context(), []byte("test config"), evidence, 1024)
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(tail, []byte("layers:\n"))
	if start < 0 {
		t.Fatal("missing extension metadata")
	}
	raw, _, _ := bytes.Cut(tail[start:], []byte{0})
	// A newc entry ending on a four-byte boundary has no NUL padding.
	raw, _, _ = bytes.Cut(raw, []byte("070701"))
	var cfg extensions.Config
	if err = yaml.Unmarshal(raw, &cfg); err != nil || len(cfg.Layers) != 1 {
		t.Fatalf("invalid extension metadata: %v", err)
	}
	layer := cfg.Layers[0]
	if layer.Image != "embedded-config.sqsh" || layer.Metadata.ExtraInfo != base64.StdEncoding.EncodeToString(evidence) {
		t.Fatal("lost inspection evidence")
	}
}
