package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"
	"time"

	sx509 "github.com/siderolabs/crypto/x509"
	talosconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	source "github.com/theking90000/chomage/packages/git"
	"github.com/theking90000/chomage/packages/git/editor"
	"github.com/theking90000/chomage/packages/identity"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/topology"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
	"github.com/theking90000/chomage/runner"
)

const exportUsage = `Read committed HEAD offline. Unlock the Git identities when prompted.
  chomage export wireguard [--member NAME]
  chomage export kubeconfig [--duration 7d]
  chomage export talosconfig [--duration 7d]

WireGuard defaults to the cluster's accessFrom member. Kubeconfig and talosconfig
grant admin access via the lowest declared control-plane WireGuard IP.
Duration accepts whole days or Go durations such as 12h or 30m.
The certificate expires no later than its CA.
All commands write only the configuration to stdout. It contains a private key.`

func exportConfig(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, exportUsage)
		return nil
	}
	flags := flag.NewFlagSet("chomage export "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var job configExport
	var duration string
	switch args[0] {
	case "wireguard":
		flags.StringVar(&job.member, "member", "", "")
	case "kubeconfig":
		job.client = kubeconfig
	case "talosconfig":
		job.client = talosConfig
	default:
		return errors.New(exportUsage)
	}
	if job.client != nil {
		flags.StringVar(&duration, "duration", "7d", "")
	}
	if err := flags.Parse(args[1:]); err == flag.ErrHelp {
		fmt.Fprintln(out, exportUsage)
		return nil
	} else if err != nil || flags.NArg() != 0 {
		return errors.New(exportUsage)
	}
	if job.client != nil {
		d, err := certificateDuration(duration)
		if err != nil {
			return err
		}
		job.lifetime = d
	}
	defer func() { clear(job.data) }()
	if err := job.load(); err != nil {
		return err
	}
	_, err := out.Write(job.data)
	return err
}

func certificateDuration(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 32)
		if err != nil {
			return 0, errors.New("expected a whole number of days, e.g. 7d")
		}
		s = strconv.FormatUint(n*24, 10) + "h"
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Second || d%time.Second != 0 {
		return 0, errors.New("expected a positive whole-second duration, e.g. 12h or 7d")
	}
	return d, nil
}

type configExport struct {
	client   func(context.Context, time.Duration) ([]byte, error)
	member   string
	lifetime time.Duration
	data     []byte
}

// Pin the Git snapshot for every pass. Only local resource definitions,
// identity resolution and network planning run here, never host enrollment.
func (e *configExport) load() error {
	prefix, err := git(nil, "rev-parse", "--show-prefix")
	if err != nil {
		return err
	}
	if prefix != "" {
		return errors.New("run from the repository root")
	}
	head, err := git(nil, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	session, err := editor.Open(".", head)
	if err != nil {
		return err
	}
	if e.client == nil && e.member == "" {
		w := wizard{Session: session}
		name, err := w.cluster()
		if err != nil {
			return err
		}
		c, err := session.Get(id("", "Cluster", name))
		if err != nil {
			return errors.New("select a NetworkMember with --member")
		}
		e.member, _ = c.Spec()["accessFrom"].(string)
		if e.member == "" {
			return errors.New("missing Cluster.accessFrom, select a NetworkMember with --member")
		}
	}
	definitions := compose.Group{credentials.New(), identity.Resources(), network.Resources()}
	if e.client != nil {
		definitions = append(definitions, kubernetes.New(), machine.New(), talos.New(), talosenrollment.Resources())
	}
	root := compose.Sequential{definitions, source.Reconciler{Commit: head}, identity.New(compose.Sequential{network.New(), e})}
	var local server.Reconciler
	defer local.Destroy()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	result, err := runner.Run(server.WithChild(ctx, root), &local)
	if err != nil {
		return err
	}
	if result.State != base.Converged {
		return fmt.Errorf("cannot export from Git: %s", result.Message)
	}
	return nil
}

func (e *configExport) Reconcile(ctx context.Context) (base.Result, error) {
	var err error
	if e.client != nil {
		e.data, err = e.client(ctx, e.lifetime)
	} else {
		e.data, err = wireguardConfig(ctx, e.member)
	}
	if err != nil {
		return base.Result{}, err
	}
	return base.Result{State: base.Converged}, nil
}

func wireguardConfig(ctx context.Context, name string) ([]byte, error) {
	view, err := network.Current(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("NetworkMember/%s: %w", name, err)
	}
	text, err := credentials.Resolve(ctx, credentials.Ref{Name: view.Key})
	if err != nil {
		return nil, err
	}
	defer clear(text)
	key, public, err := topology.ParsePrivateKey(text)
	defer clear(key)
	if err != nil || public != view.PublicKey {
		return nil, errors.New("WireGuard key does not match the selected member")
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "[Interface]\nAddress = %s\nPrivateKey = %s\n", view.Topology.Address, base64.StdEncoding.EncodeToString(key))
	if view.Endpoint != "" {
		ep, err := netip.ParseAddrPort(view.Endpoint)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&buf, "ListenPort = %d\n", ep.Port())
	}
	for _, peer := range view.Topology.Peers {
		fmt.Fprintf(&buf, "\n[Peer]\nPublicKey = %s\nAllowedIPs = %s\n", peer.PublicKey, strings.Join(peer.AllowedIPs, ", "))
		if peer.Endpoint != "" {
			fmt.Fprintf(&buf, "Endpoint = %s\n", peer.Endpoint)
		}
	}
	return buf.Bytes(), nil
}

func kubeconfig(ctx context.Context, lifetime time.Duration) ([]byte, error) {
	route, err := talosenrollment.KubernetesEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	if len(route.Addresses) == 0 {
		return nil, errors.New("no declared Kubernetes control plane")
	}
	auth, err := talos.KubernetesClientTLS(ctx, route.Configuration, lifetime)
	if err != nil {
		return nil, err
	}
	ca, client, err := clientPEM(auth)
	if err != nil {
		return nil, err
	}
	defer clear(client.Key)
	cfg := api.NewConfig()
	name := route.Cluster
	user := "admin@" + name
	cfg.Clusters[name] = &api.Cluster{
		Server:                   "https://" + netip.AddrPortFrom(route.Addresses[0], 6443).String(),
		TLSServerName:            auth.ServerName,
		CertificateAuthorityData: ca,
	}
	cfg.AuthInfos[user] = &api.AuthInfo{
		ClientCertificateData: client.Crt,
		ClientKeyData:         client.Key,
	}
	cfg.Contexts[name] = &api.Context{Cluster: name, AuthInfo: user}
	cfg.CurrentContext = name
	return clientcmd.Write(*cfg)
}

func talosConfig(ctx context.Context, lifetime time.Duration) ([]byte, error) {
	route, err := talosenrollment.TalosEndpoint(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := route.Address.String()
	auth, err := talos.ClientTLS(ctx, route.Configuration, endpoint, lifetime)
	if err != nil {
		return nil, err
	}
	ca, client, err := clientPEM(auth)
	if err != nil {
		return nil, err
	}
	defer clear(client.Key)
	return talosconfig.NewConfig(route.Cluster, []string{endpoint}, ca, client).Bytes()
}

func clientPEM(auth *tls.Config) ([]byte, *sx509.PEMEncodedCertificateAndKey, error) {
	cert := auth.Certificates[0]
	// Recover only the public CA from the verified chain. The CA signing key
	// stays with the issuer.
	chains, err := cert.Leaf.Verify(x509.VerifyOptions{Roots: auth.RootCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err != nil {
		return nil, nil, errors.New("cannot verify client certificate")
	}
	chain := chains[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		return nil, nil, err
	}
	defer clear(key)
	pemCert := func(c *x509.Certificate) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	return pemCert(chain[len(chain)-1]), &sx509.PEMEncodedCertificateAndKey{
		Crt: pemCert(cert.Leaf),
		Key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
	}, nil
}
