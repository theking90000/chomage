package talos

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/constants"
)

func TestMaintenanceTLS(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const ip = "10.68.0.2"
	cert := func(name string) tls.Certificate {
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, IPAddresses: []net.IP{net.ParseIP(ip)}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	}
	dial := func(c tls.Certificate) net.Conn {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			_ = tls.Server(b, &tls.Config{Certificates: []tls.Certificate{c}, NextProtos: []string{"h2"}}).HandshakeContext(ctx)
		}()
		return a
	}
	installed := cert("installed")
	auth := &tls.Config{ServerName: ip, RootCAs: x509.NewCertPool(), Certificates: []tls.Certificate{installed}}
	auth.RootCAs.AddCert(installed.Leaf)
	if pin, err := MaintenanceTLS(ctx, dial(installed), auth); err != nil || pin != nil {
		t.Fatalf("installed server: %v", err)
	}
	if _, err := MaintenanceTLS(ctx, dial(cert("unknown")), auth); err == nil {
		t.Fatal("untrusted installed endpoint accepted")
	}
	guest := cert(constants.MaintenanceServiceCommonName)
	pin, err := MaintenanceTLS(ctx, dial(guest), auth)
	if err != nil || pin == nil || len(pin.Certificates) != 0 || pin.InsecureSkipVerify {
		t.Fatalf("maintenance TLS: %v", err)
	}
	verify := func(c tls.Certificate) error {
		conn := dial(c)
		defer conn.Close()
		return tls.Client(conn, pin).HandshakeContext(ctx)
	}
	if err = verify(guest); err != nil {
		t.Fatal(err)
	}
	if verify(cert(constants.MaintenanceServiceCommonName)) == nil {
		t.Fatal("accepted a different maintenance certificate")
	}
}
