package talos

import (
	"os"
	"slices"
	"testing"
	"time"

	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/role"
)

func TestServiceAccountClient(t *testing.T) {
	path := t.TempDir() + "/config"
	bundle, err := secrets.NewBundle(secrets.NewClock(), config.TalosVersion1_15, secrets.WithECDSAServiceAccountKey())
	if err != nil {
		t.Fatal(err)
	}
	ca := bundle.Certs.OS
	cert, err := secrets.NewAdminCertificateAndKey(time.Now(), ca, role.MakeSet(role.Admin), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	data, err := clientconfig.NewConfig("pod", []string{"talos.default"}, ca.Crt, cert).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TALOSCONFIG", path)
	if _, err := ClientFromContext(t.Context()); err == nil {
		t.Fatal("used ambient credentials")
	}
	ctx := WithTalosconfigFile(t.Context(), path)
	c, err := ClientFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !slices.Equal(c.api.GetEndpoints(), []string{"talos.default:50000"}) {
		t.Fatal("wrong Talos service endpoint")
	}
	if err := os.WriteFile(path, []byte("context: missing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ClientFromContext(ctx); err == nil {
		t.Fatal("reused stale credentials")
	}
}
