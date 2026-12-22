package talosconfig

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"slices"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func TestInitialClientsBeforeBootstrap(t *testing.T) {
	r := synthetic(t)
	// Older pins still permit client access for inspection and recovery.
	r.TalosVersion, r.KubernetesVersion = "v1.13.4", "v1.36.3"
	timeBefore := time.Now().UTC().Truncate(time.Second)
	pins, talos, kube, err := InitialClients(t.Context(), r)
	must(t, err)
	defer clear(talos)
	defer clear(kube)
	if pins.SystemUID != "" || !coreapi.Digest(pins.KubernetesCA) || !coreapi.Digest(pins.TalosCA) || pins.KubernetesCA == pins.TalosCA {
		t.Fatal("invalid initial trust")
	}
	s, err := parseSecrets(r.Secrets)
	must(t, err)
	if !s.excludesSigners(talos) || !s.excludesSigners(kube) {
		t.Fatal("operator credentials contain signing material")
	}
	pins.SystemUID = "12345678-9abc-4def-b012-3456789abcde"
	c := instance.Config{
		Cluster: instance.Cluster{
			Name: r.Name, Talos: r.TalosVersion, Kubernetes: r.KubernetesVersion, Flux: "v2.7.1", Trust: pins,
		},
		Machines: map[string]coreapi.Machine{r.Hostname: {
			Role: r.Role, Address: r.Endpoint.String(), Arch: "amd64", Firmware: "uefi",
			Identity: coreapi.Identity{
				UUID: "11111111-2222-4333-8444-555555555555", MAC: "02:00:00:00:00:11", Disk: r.Disk, Bytes: 16 << 30,
			},
		}},
	}
	must(t, observe.CheckProfiles(c, talos, kube))
	c.Cluster.Trust.TalosCA, c.Cluster.Trust.KubernetesCA = pins.KubernetesCA, pins.TalosCA
	if observe.CheckProfiles(c, talos, kube) == nil {
		t.Fatal("crossed trust pins verified")
	}
	c.Cluster.Trust = pins
	if observe.CheckProfiles(c, talos, bytes.ReplaceAll(kube, []byte(r.Endpoint.String()), []byte("192.0.2.11"))) == nil {
		t.Fatal("kubeconfig with foreign endpoint verified")
	}
	doc := documents(kube)[0]
	if doc["current-context"] != "admin@synthetic" || text(members(doc, "contexts")[0], "context", "namespace") != "default" {
		t.Fatal("unexpected Kubernetes context")
	}
	user := members(doc, "users")[0]
	leaf := (ca{text(user, "user", "client-certificate-data"), text(user, "user", "client-key-data")}).pair()
	root := s.Certs.K8s.pair()
	if leaf == nil || leaf.CheckSignatureFrom(root) != nil || leaf.IsCA || leaf.Subject.CommonName != "admin" ||
		!slices.Equal(leaf.Subject.Organization, []string{"system:masters"}) ||
		leaf.KeyUsage != x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment ||
		!slices.Equal(leaf.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}) ||
		leaf.NotBefore.Before(timeBefore.Add(-10*time.Second)) || leaf.NotBefore.Before(root.NotBefore) ||
		leaf.NotAfter.After(root.NotAfter) || leaf.NotAfter.Before(timeBefore.Add(365*24*time.Hour)) ||
		leaf.NotAfter.After(time.Now().Add(365*24*time.Hour)) {
		t.Fatal("unexpected Kubernetes administrator certificate")
	}
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Fatal("unexpected administrator key type")
	}
	if observe.CheckProfilesAt(c, talos, kube, time.Time{}, leaf.NotAfter.Add(time.Second)) == nil {
		t.Fatal("expired Kubernetes administrator still accepted")
	}
}

func TestRejectInvalidAdminInputs(t *testing.T) {
	r := synthetic(t)
	base, err := parseSecrets(r.Secrets)
	must(t, err)
	for name, change := range map[string]func(*Request, *secrets){
		"worker":             func(r *Request, _ *secrets) { r.Role = "worker" },
		"identity mismatch":  func(_ *Request, s *secrets) { s.Certs.K8s.Key = s.Certs.Etcd.Key },
		"shared CA":          func(_ *Request, s *secrets) { s.Certs.K8s = s.Certs.OS },
		"shared account key": func(_ *Request, s *secrets) { s.Certs.K8sServiceAccount.Key = s.Certs.K8s.Key },
		"missing key":        func(_ *Request, s *secrets) { s.Certs.OS.Key = "" },
		"missing token":      func(_ *Request, s *secrets) { s.TrustdInfo.Token = "" },
		"unsafe endpoint":    func(r *Request, _ *secrets) { r.Endpoint = ip("10.96.0.2") },
	} {
		t.Run(name, func(t *testing.T) {
			req, s := r, *base
			change(&req, &s)
			raw, err := yaml.Marshal(s)
			must(t, err)
			defer clear(raw)
			req.Secrets = raw
			pins, talos, kube, err := InitialClients(t.Context(), req)
			if err == nil || pins != (instance.Trust{}) || talos != nil || kube != nil {
				t.Fatal("invalid request produced initial credentials")
			}
		})
	}
}

func TestKubernetesAccessClient(t *testing.T) {
	r := synthetic(t)
	r.NodeCount = 2
	const uid = "11223344-5566-7788-9900-aabbccddeeff"
	grant := coreapi.KubernetesAccess{Rules: []coreapi.KubernetesRule{{
		Namespaces: []string{"development"}, APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"},
	}}}
	before := time.Now().Truncate(time.Second)
	cfg, err := UserConfig(t.Context(), r, "alice", uid, grant)
	must(t, err)
	defer clear(cfg)
	s, err := parseSecrets(r.Secrets)
	must(t, err)
	doc := documents(cfg)[0]
	cluster := members(doc, "clusters")[0]
	user := members(doc, "users")[0]
	client := (ca{text(user, "user", "client-certificate-data"), text(user, "user", "client-key-data")}).pair()
	if !s.excludesSigners(cfg) || client == nil || client.CheckSignatureFrom(s.Certs.K8s.pair()) != nil ||
		client.Subject.CommonName != coreapi.KubernetesUser(uid) || len(client.Subject.Organization) != 0 || client.IsCA ||
		!slices.Equal(client.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}) ||
		client.NotAfter.Before(before.Add(24*time.Hour)) || client.NotAfter.After(time.Now().Add(24*time.Hour)) ||
		text(cluster, "cluster", "server") != r.clusterEndpoint() || text(cluster, "cluster", "tls-server-name") != instance.KubernetesServerName ||
		text(cluster, "cluster", "certificate-authority-data") != s.Certs.K8s.Crt ||
		doc["current-context"] != "access-alice@"+r.Name || text(members(doc, "contexts")[0], "context", "namespace") != "development" {
		t.Fatal("invalid user client, trust or credential scope")
	}
	for _, bad := range []string{"", "system:masters", "admin"} {
		if raw, err := UserConfig(t.Context(), r, "alice", bad, grant); err == nil || raw != nil {
			t.Fatal("invalid identity signed")
		}
	}
	grant = coreapi.KubernetesAccess{ClusterRole: "cluster-admin"}
	wide, err := UserConfig(t.Context(), r, "alice", uid, grant)
	must(t, err)
	defer clear(wide)
	doc = documents(wide)[0]
	user = members(doc, "users")[0]
	client = (ca{text(user, "user", "client-certificate-data"), text(user, "user", "client-key-data")}).pair()
	if client == nil || client.Subject.CommonName != coreapi.KubernetesUser(uid) || len(client.Subject.Organization) != 0 || text(members(doc, "contexts")[0], "context", "namespace") != "default" {
		t.Fatal("cluster role must use the revocable client identity")
	}
}
