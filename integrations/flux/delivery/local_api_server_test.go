//go:build linux && localapi

package delivery

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// This test can only run inside the networkless namespace created by
// tests/local_api.sh. No address, client profile or executable is selectable.
func isolatedAPI(t *testing.T) string {
	t.Helper()
	host, err := os.Hostname()
	must(t, err)
	if host != "chomage-local-api" || os.Geteuid() != 1000 || os.Getenv("PATH") != "/bin" {
		t.Fatal("run with tests/local_api.sh inside the disposable sandbox")
	}
	links, err := net.Interfaces()
	must(t, err)
	status, err := os.ReadFile("/proc/self/status")
	must(t, err)
	var fs unix.Statfs_t
	must(t, unix.Statfs("/tmp", &fs))
	if len(links) != 1 || links[0].Name != "lo" || fs.Type != unix.TMPFS_MAGIC ||
		!bytes.Contains(status, []byte("CapEff:\t0000000000000000\n")) ||
		!bytes.Contains(status, []byte("NoNewPrivs:\t1\n")) {
		t.Fatal("sandbox isolation checks failed")
	}
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	return dir
}

// Keep the CA, API serving key, client and service account issuer independent.
// All files and server state live on the private mount, even on interruption.
func localPKI(t *testing.T, dir string) string {
	t.Helper()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, data, 0600))
		return path
	}
	generate := func(name string) *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(t, err)
		if name != "ca" {
			der, err := x509.MarshalPKCS8PrivateKey(k)
			must(t, err)
			write(name+".key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
		}
		return k
	}
	ca := generate("ca")
	now := time.Now()
	var issuer *x509.Certificate
	for i, name := range []string{"ca", "server", "client"} {
		leaf := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: "local-" + name},
			NotBefore: now.Add(-time.Minute), NotAfter: now.Add(20 * time.Minute), KeyUsage: x509.KeyUsageDigitalSignature}
		key := ca
		switch name {
		case "ca":
			leaf.IsCA, leaf.BasicConstraintsValid, leaf.KeyUsage = true, true, x509.KeyUsageCertSign
			issuer = leaf
		case "server":
			key = generate(name)
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			leaf.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
		case "client":
			key = generate(name)
			leaf.Subject.Organization = []string{"system:masters"}
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		der, err := x509.CreateCertificate(rand.Reader, leaf, issuer, &key.PublicKey, ca)
		must(t, err)
		write(name+".crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}
	pub, err := x509.MarshalPKIXPublicKey(&generate("issuer").PublicKey)
	must(t, err)
	write("issuer.pub", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
	// Match the self-contained profile required by the native API client.
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		must(t, err)
		return data
	}
	return write("kubeconfig", encode(t, obj{
		"apiVersion": "v1", "kind": "Config", "current-context": "local",
		"clusters": []obj{{"name": "local", "cluster": obj{"server": "https://127.0.0.1:6443", "certificate-authority-data": read("ca.crt")}}},
		"contexts": []obj{{"name": "local", "context": obj{"cluster": "local", "user": "local"}}},
		"users":    []obj{{"name": "local", "user": obj{"client-certificate-data": read("client.crt"), "client-key-data": read("client.key")}}},
	}))
}

// The production profile gate intentionally excludes 127.0.0.1. Use the
// existing command seam to supply only the generated loopback kubeconfig.
type localAPI string

type bounded struct{ b bytes.Buffer }

func (w *bounded) Write(p []byte) (int, error) {
	if len(p) > 4<<20-w.b.Len() {
		return 0, errors.New("excessive test process output")
	}
	return w.b.Write(p)
}

func (a localAPI) run(ctx context.Context, data []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/bin/kubectl-1.37", append([]string{"--kubeconfig", string(a), "--context", "local", "--request-timeout=12s"}, args...)...)
	cmd.Env = []string{"LC_ALL=C", "KUBECONFIG=" + string(a), "HOME=/nonexistent"}
	cmd.Dir, cmd.Stdin = "/", bytes.NewReader(data)
	var out, diag bounded
	cmd.Stdout, cmd.Stderr = &out, &diag
	if err := cmd.Run(); err != nil || diag.b.Len() != 0 {
		// Only the synthetic controller adds the Flux v2.10.2 finalizer.
		// Every bootstrap operation must still return empty stderr.
		const warning = "Warning: metadata.finalizers: \"finalizers.fluxcd.io\": prefer a domain-qualified finalizer name including a path (/) to avoid accidental conflicts with other finalizer writers\n"
		if err == nil && slices.Contains(args, "--field-manager=local-controller") && diag.b.String() == warning {
			return out.b.Bytes(), nil
		}
		// Never echo a Secret, patch body, or raw diagnostic.
		for _, tag := range []string{"Forbidden", "NotFound", "Invalid", "Unauthorized", "AlreadyExists", "Conflict", "ServiceUnavailable", "timeout", "connection refused", "Warning:", "permission denied", "read-only file system"} {
			if bytes.Contains(diag.b.Bytes(), []byte(tag)) {
				return nil, fmt.Errorf("local kubectl %s (%s)", args[0], tag)
			}
		}
		return nil, fmt.Errorf("local kubectl %s failed or produced unexpected stderr", args[0])
	}
	return out.b.Bytes(), nil
}

func localProcess(t *testing.T, dir string, ready func() bool, name string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/"+name, args...)
	cmd.Dir = dir
	var log bounded
	cmd.Stderr, cmd.Stdout = &log, &log
	must(t, cmd.Start())
	end := make(chan error, 1)
	go func() { end <- cmd.Wait(); close(end) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-end })
	deadline := time.After(35 * time.Second)
	for {
		select {
		case err := <-end:
			// No workload, client request body or Secret exists at startup.
			msg := strings.TrimSpace(log.b.String())
			if len(msg) > 1024 {
				msg = msg[len(msg)-1024:]
			}
			t.Fatalf("%s failed to start, %v, %s", name, err, msg)
		case <-deadline:
			t.Fatalf("%s failed readiness", name)
		case <-time.After(200 * time.Millisecond):
			if ready() {
				return
			}
		}
	}
}

func startLocalAPI(t *testing.T) localAPI {
	t.Helper()
	dir := isolatedAPI(t)
	api := localAPI(localPKI(t, dir))
	localProcess(t, dir, func() bool {
		cl := http.Client{Timeout: time.Second}
		resp, err := cl.Get("http://127.0.0.1:2379/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, "etcd", "--name=local", "--data-dir="+dir+"/etcd", "--log-level=error",
		"--listen-client-urls=http://127.0.0.1:2379", "--advertise-client-urls=http://127.0.0.1:2379",
		"--listen-peer-urls=http://127.0.0.1:2380", "--initial-advertise-peer-urls=http://127.0.0.1:2380", "--initial-cluster=local=http://127.0.0.1:2380")
	localProcess(t, dir, func() bool {
		b, err := api.run(t.Context(), nil, "get", "--raw=/readyz")
		return err == nil && strings.TrimSpace(string(b)) == "ok"
	}, "kube-apiserver", "--etcd-servers=http://127.0.0.1:2379", "--bind-address=127.0.0.1", "--advertise-address=127.0.0.1",
		// The default endpoint reconciler requires a non-loopback address.
		"--endpoint-reconciler-type=none", "--secure-port=6443", "--service-cluster-ip-range=10.96.0.0/16", "--authorization-mode=Node,RBAC", "--anonymous-auth=false",
		"--client-ca-file=ca.crt", "--tls-cert-file=server.crt", "--tls-private-key-file=server.key",
		"--service-account-issuer=https://kubernetes.default.svc", "--service-account-signing-key-file=issuer.key", "--service-account-key-file=issuer.pub")
	b, err := api.run(t.Context(), nil, "version", "-o", "json")
	must(t, err)
	var version obj
	must(t, json.Unmarshal(b, &version))
	if field(version, "serverVersion", "gitVersion") != "v1.37.1" || field(version, "clientVersion", "gitVersion") != "v1.37.1" {
		t.Fatal("unexpected Kubernetes server or client version")
	}
	return api
}
