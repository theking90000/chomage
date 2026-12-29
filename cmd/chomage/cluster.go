package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"filippo.io/age"
	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/constants"
	"go.yaml.in/yaml/v4"
	"golang.org/x/crypto/ssh"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/packages/git/editor"
)

func (w *wizard) cluster() (string, error) {
	items, err := w.List()
	if err != nil {
		return "", err
	}
	name := ""
	for _, r := range items {
		if r.ID() == id("", "Cluster", r.ID().Name) {
			if name != "" {
				return "", errors.New("expected only one Cluster in this repository")
			}
			name = r.ID().Name
		}
	}
	return name, nil
}

func (w *wizard) setup() error {
	existing, err := w.cluster()
	if err != nil {
		return err
	}
	if existing != "" {
		return errors.New("cluster already exists, use chomage machine add")
	}
	name := w.ask("Cluster name", "prod")
	if len(validation.IsDNS1123Label(name)) != 0 {
		return errors.New("use a lowercase DNS label for the cluster")
	}
	if err = w.identity(); err != nil {
		return err
	}
	w.stem, w.beside = "network", nil
	w.section("Private network  /  workstation")
	subnet, err := netip.ParsePrefix(w.ask("WireGuard subnet", "10.68.0.0/24"))
	if err != nil || !subnet.Addr().Is4() || !subnet.Addr().IsPrivate() || subnet != subnet.Masked() || subnet.Bits() < 16 || subnet.Bits() > 30 ||
		subnet.Overlaps(netip.MustParsePrefix(constants.DefaultIPv4PodCIDR)) || subnet.Overlaps(netip.MustParsePrefix(constants.DefaultIPv4ServiceCIDR)) {
		return fmt.Errorf("choose a private IPv4 /16 to /30 outside %s and %s", constants.DefaultIPv4PodCIDR, constants.DefaultIPv4ServiceCIDR)
	}
	if err = w.add(id("networking", "Network", name+"-net"), spec{"subnet": subnet.String()}); err != nil {
		return err
	}
	if err = w.member("workstation", name+"-net", subnet.Addr().Next(), ""); err != nil {
		return err
	}
	if err = w.configure(name); err != nil {
		return err
	}
	if w.yes("Add the first control plane now?", true) {
		if err = w.machine(true); err != nil {
			return err
		}
	}
	if w.yes("Declare the in-cluster operator?", false) {
		return w.operator()
	}
	return w.err
}

func (w *wizard) configure(name string) error {
	w.stem, w.beside = "cluster", nil
	b, err := secrets.NewBundle(secrets.NewClock(), config.TalosVersion1_15, secrets.WithECDSAServiceAccountKey())
	if err != nil {
		return err
	}
	kube := spec{"certs": spec{"k8s": b.Certs.K8s, "k8saggregator": b.Certs.K8sAggregator, "k8sserviceaccount": b.Certs.K8sServiceAccount}, "secrets": b.Secrets}
	for _, item := range []struct {
		name  string
		value any
	}{
		{"talos", b.Certs.OS}, {"secret", b.Cluster.Secret}, {"trust", b.TrustdInfo.Token}, {"etcd", b.Certs.Etcd}, {"kubernetes", kube},
	} {
		data, err := yaml.Dump(item.value)
		if err != nil {
			return err
		}
		if err = w.credential(name+"-"+item.name, data); err != nil {
			return err
		}
	}
	for _, r := range []struct {
		key    editor.ID
		fields spec
	}{
		{id("", "Cluster", name), spec{"id": b.Cluster.ID, "secret": name + "-secret", "trustdToken": name + "-trust", "talosCA": name + "-talos", "accessFrom": "workstation"}},
		{id("etcd", "EtcdConfiguration", name+"-store"), spec{"ca": name + "-etcd"}},
		{id("kubernetes", "KubernetesConfiguration", name+"-services"), spec{
			"version":    constants.DefaultKubernetesVersion,
			"podSubnets": []string{constants.DefaultIPv4PodCIDR}, "serviceSubnets": []string{constants.DefaultIPv4ServiceCIDR},
			"credentials": name + "-kubernetes", "allowSchedulingOnControlPlanes": true,
		}},
		{id("talos", "TalosConfiguration", "control"), spec{"cluster": name, "type": "controlplane", "kubernetes": name + "-services", "etcd": name + "-store"}},
		{id("talos", "TalosConfiguration", "worker"), spec{"cluster": name, "type": "worker", "kubernetes": name + "-services"}},
	} {
		if err = w.add(r.key, r.fields); err != nil {
			return err
		}
	}
	return nil
}

func (w *wizard) member(name, network string, ip netip.Addr, endpoint string) error {
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		return err
	}
	defer clear(key[:])
	ref := name + "-wireguard"
	if err = w.credential(ref, base64.StdEncoding.AppendEncode(nil, key[:])); err != nil {
		return err
	}
	fields := spec{"network": network, "address": ip.String(), "key": ref}
	if endpoint != "" {
		fields["endpoint"] = endpoint
	}
	return w.add(id("networking", "NetworkMember", name), fields)
}

// Skip names already used by a host or any declaration it would create.
func nextHostname(items []editor.Resource) string {
	used := make(map[editor.ID]bool, len(items))
	for _, r := range items {
		used[r.ID()] = true
	}
	for i := 1; ; i++ {
		name := fmt.Sprintf("node%02d", i)
		if !used[id("", "Machine", name)] && !used[id("networking", "NetworkMember", name)] &&
			!used[id("talos", "TalosEnrollment", name)] && !used[id("credentials", "Credential", name+"-ssh")] &&
			!used[id("credentials", "Credential", name+"-wireguard")] {
			return name
		}
	}
}

func (w *wizard) machine(first bool) error {
	cluster, err := w.cluster()
	if err != nil {
		return err
	}
	if cluster == "" {
		return errors.New("run chomage init first")
	}
	w.section("Machine  /  " + cluster)
	items, err := w.List()
	if err != nil {
		return err
	}
	name := w.ask("Hostname", nextHostname(items))
	if len(validation.IsDNS1123Label(name)) != 0 {
		return errors.New("use a lowercase DNS label for the hostname")
	}
	w.stem, w.beside = name, nil
	role := "control"
	if !first && !w.yes("Control plane? Choose no for a worker", false) {
		role = "worker"
	}
	cfg, err := w.Get(id("talos", "TalosConfiguration", role))
	if err != nil || cfg.Spec()["cluster"] != cluster {
		return fmt.Errorf("expected TalosConfiguration/%s for %s", role, cluster)
	}
	host := w.ask("SSH address", "")
	user := w.ask("SSH user", "root")
	key, err := w.sshKey("SSH", "chomage-"+name, "Add this public key to the SSH user’s ~/.ssh/authorized_keys on the machine.")
	if err != nil {
		return err
	}
	defer clear(key)
	endpoint := w.ask("WireGuard IPv4 endpoint", host+":51820")
	if err = w.allocate(cluster, name, endpoint); err != nil {
		return err
	}
	if err = w.credential(name+"-ssh", key); err != nil {
		return err
	}
	provision := spec{"address": host, "user": user, "key": name + "-ssh"}
	if err = w.add(id("", "Machine", name), spec{"provisioning": spec{"ssh": provision}}); err != nil {
		return err
	}
	return w.add(id("talos", "TalosEnrollment", name), spec{"machine": name, "configuration": role, "network": spec{"member": name}})
}

func (w *wizard) allocate(cluster, name, endpoint string) error {
	c, err := w.Get(id("", "Cluster", cluster))
	if err != nil {
		return err
	}
	access, _ := c.Spec()["accessFrom"].(string)
	workstation, err := w.Get(id("networking", "NetworkMember", access))
	if err != nil {
		return err
	}
	network, _ := workstation.Spec()["network"].(string)
	n, err := w.Get(id("networking", "Network", network))
	if err != nil {
		return err
	}
	subnet, _ := n.Spec()["subnet"].(string)
	pool, err := netip.ParsePrefix(subnet)
	if err != nil || !pool.Addr().Is4() {
		return errors.New("invalid network subnet")
	}
	ep, err := netip.ParseAddrPort(endpoint)
	if err != nil || !ep.Addr().Is4() || !ep.Addr().IsGlobalUnicast() || ep.Port() == 0 || pool.Contains(ep.Addr()) || ep.String() != endpoint {
		return errors.New("expected an IPv4:port endpoint outside the WireGuard subnet")
	}
	items, err := w.List()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, r := range items {
		if r.ID() != id("networking", "NetworkMember", r.ID().Name) || r.Spec()["network"] != network {
			continue
		}
		if r.Spec()["endpoint"] == endpoint {
			return errors.New("WireGuard endpoint already in use")
		}
		addr, _ := r.Spec()["address"].(string)
		used[addr] = true
	}
	for ip := pool.Addr().Next(); pool.Contains(ip.Next()); ip = ip.Next() {
		if !used[ip.String()] {
			fmt.Fprintf(w.out, "  │  Assigned %s on %s\n", ip, network)
			return w.member(name, network, ip, endpoint)
		}
	}
	return errors.New("no usable WireGuard addresses left")
}

func (w *wizard) sshKey(label, comment, instructions string) ([]byte, error) {
	if w.yes("Generate a new "+label+" key?", true) {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		defer clear(private)
		block, err := ssh.MarshalPrivateKey(private, comment)
		if err != nil {
			return nil, err
		}
		defer clear(block.Bytes)
		key, err := ssh.NewPublicKey(public)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(w.out, "\n  ✓  Generated an Ed25519 key pair.\n  │  %s\n\n%s %s\n\n", instructions, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), comment)
		if !w.yes("Continue?", true) {
			return nil, errors.New("cancelled before saving the generated key")
		}
		return pem.EncodeToMemory(block), nil
	}
	key, err := w.file(label + " private key file")
	if err != nil {
		return nil, err
	}
	if _, err = ssh.ParsePrivateKey(key); err != nil {
		return nil, errors.New("expected an SSH private key without a passphrase")
	}
	return key, nil
}

func (w *wizard) operator() error {
	name, err := w.cluster()
	if err != nil {
		return err
	}
	if name == "" {
		return errors.New("run chomage init first")
	}
	items, err := w.List()
	if err != nil {
		return err
	}
	for _, r := range items {
		if r.ID() == id("operator", "Operator", r.ID().Name) || (r.ID() == id("packages", "Package", r.ID().Name) && r.Spec()["chart"] == "chomage-operator") {
			return errors.New("an operator is already configured")
		}
	}
	clusterID := id("", "Cluster", name)
	w.beside = &clusterID
	w.section("Operator  /  " + name)
	repo := w.ask("Chart repository name", "official")
	if len(validation.IsDNS1123Subdomain(repo)) != 0 {
		return errors.New("invalid repository name")
	}
	repoID := id("packages", "Repository", repo)
	if _, err := w.Get(repoID); errors.Is(err, editor.ErrNotFound) {
		url := w.ask("OCI repository URL", "oci://ghcr.io/theking90000/chomage")
		if !regexp.MustCompile(`^oci://[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)*/?$`).MatchString(url) {
			return errors.New("invalid OCI repository URL")
		}
		if err := w.add(repoID, spec{"url": url}); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	version := w.ask("Operator chart version", "")
	if !regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`).MatchString(version) {
		return errors.New("invalid chart tag")
	}
	fields := spec{"chart": "chomage-operator", "repositoryRef": spec{"name": repo}, "version": version}
	if w.yes("Configure Flux to apply a Git branch over SSH?", false) {
		remote := w.ask("Repository SSH URL", "")
		u, err := url.Parse(remote)
		if err != nil || u.Scheme != "ssh" || u.Hostname() == "" || len(u.Path) < 2 || strings.Contains(remote, " ") {
			return errors.New("expected ssh://git@host/owner/repo.git")
		}
		if _, ok := u.User.Password(); ok || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("omit passwords from the repository URL")
		}
		branch := w.ask("Branch", "main")
		if _, err = git(nil, "check-ref-format", "--branch", branch); err != nil {
			return errors.New("invalid branch name")
		}
		key, err := w.sshKey("SSH deploy", "chomage-"+name+"-deploy", "Register this public key as a read-only deploy key on the Git repository.")
		if err != nil {
			return err
		}
		defer clear(key)
		hosts, err := w.file("Verified known_hosts file")
		if err != nil {
			return err
		}
		// Give the operator a separate identity with access only to the deploy key.
		op, err := age.GenerateHybridIdentity()
		if err != nil {
			return err
		}
		if err = w.credential(name+"-operator", []byte(op.String())); err != nil {
			return err
		}
		fields["values"] = spec{"identity": spec{"credential": name + "-operator"}}
		data, err := yaml.Dump(spec{"identity": string(key), "known_hosts": string(hosts)})
		if err != nil {
			return err
		}
		defer clear(data)
		personal := w.recipient
		w.recipient = op.Recipient()
		defer func() { w.recipient = personal }()
		if err = w.credential(name+"-deploy", data); err != nil {
			return err
		}
		if err = w.add(id("git", "GitSync", name+"-sync"), spec{"url": remote, "branch": branch, "interval": "5m", "credentials": name + "-deploy"}); err != nil {
			return err
		}
	}
	return w.add(id("packages", "Package", "chomage-operator"), fields)
}
