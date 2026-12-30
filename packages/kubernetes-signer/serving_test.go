package kubernetessigner

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"net/netip"
	"strings"
	"testing"

	certificates "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
)

func servingRequest(t *testing.T, ip string, dns ...string) certificates.CertificateSigningRequestSpec {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	subject := pkix.Name{CommonName: "system:node:beacon", Organization: []string{"system:nodes"}}
	req := &x509.CertificateRequest{Subject: subject, IPAddresses: []net.IP{net.ParseIP(ip)}, DNSNames: dns}
	der, err := x509.CreateCertificateRequest(rand.Reader, req, key)
	if err != nil {
		t.Fatal(err)
	}
	return certificates.CertificateSigningRequestSpec{
		Username: subject.CommonName, Groups: []string{"system:nodes", "system:authenticated"},
		Request:    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}),
		SignerName: certificates.KubeletServingSignerName,
		Usages:     []certificates.KeyUsage{certificates.UsageDigitalSignature, certificates.UsageServerAuth},
	}
}

func TestServingIdentity(t *testing.T) {
	const ip = "10.68.0.2"
	valid := servingRequest(t, ip, "beacon")
	name, address, ok := servingIdentity(valid)
	if !ok || name != "beacon" || address != netip.MustParseAddr(ip) {
		t.Fatal("valid request rejected")
	}
	encipher := servingRequest(t, ip)
	encipher.Usages = append(encipher.Usages, certificates.UsageKeyEncipherment)
	if _, _, ok := servingIdentity(encipher); !ok {
		t.Fatal("IP-only request rejected")
	}
	other := valid
	other.Username = "system:node:quay"
	group := valid
	group.Groups = nil
	client := valid
	client.Usages = append(client.Usages, certificates.UsageClientAuth)
	bad := valid
	block, _ := pem.Decode(valid.Request)
	block.Bytes[len(block.Bytes)-1] ^= 1
	bad.Request = pem.EncodeToMemory(block)
	for name, s := range map[string]certificates.CertificateSigningRequestSpec{
		"signature": bad, "requester": other, "group": group, "client": client,
		"extra DNS": servingRequest(t, ip, "beacon", "quay"), "alias": servingRequest(t, ip, "quay"),
	} {
		if _, _, ok := servingIdentity(s); ok {
			t.Errorf("accepted %s", name)
		}
	}
}

type servingInventory struct{ ctx context.Context }

func (i *servingInventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestServingApproval(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv servingInventory
	root := server.WithChild(t.Context(), compose.Group{machine.New(), network.Resources(), talosenrollment.Resources(), talos.New(), kubernetes.New(), &inv})
	if _, err := host.Reconcile(root); err != nil {
		t.Fatal(err)
	}
	ctx := inv.ctx
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type obj = map[string]any
	create := func(group, kind, name string, spec obj) {
		t.Helper()
		gvr := schema.GroupVersionResource{Group: group, Version: "v1", Resource: strings.ToLower(kind) + "s"}
		_, err := api.Resource(gvr).Create(ctx, &unstructured.Unstructured{Object: obj{"apiVersion": gvr.GroupVersion().String(), "kind": kind, "metadata": obj{"name": name}, "spec": spec}}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	const ip = "10.68.0.2"
	node := &unstructured.Unstructured{Object: obj{"apiVersion": "v1", "kind": "Node", "metadata": obj{"name": "beacon", "creationTimestamp": "2026-02-01T10:00:00Z"}, "status": obj{"addresses": []any{obj{"type": "InternalIP", "address": ip}}}}}
	k := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{csrs: "CertificateSigningRequestList"}, node)
	requested := "2026-02-01T10:01:00Z"
	submit := func(name string, spec certificates.CertificateSigningRequestSpec) {
		t.Helper()
		raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&spec)
		if err != nil {
			t.Fatal(err)
		}
		_, err = k.Resource(csrs).Create(ctx, &unstructured.Unstructured{Object: obj{"apiVersion": csrs.GroupVersion().String(), "kind": "CertificateSigningRequest", "metadata": obj{"name": name, "uid": name, "resourceVersion": "1", "creationTimestamp": requested}, "spec": raw}}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	step := func(want base.State, writes int) {
		t.Helper()
		k.ClearActions()
		got, err := reconcileServing(ctx, k)
		if err != nil || got.State != want {
			t.Fatalf("expected %v, got %+v: %v", want, got, err)
		}
		for _, a := range k.Actions() {
			if a.GetVerb() == "update" {
				if a.GetSubresource() != "approval" {
					t.Fatal("wrote outside approval")
				}
				writes--
			}
		}
		if writes != 0 {
			t.Fatal("unexpected approval count")
		}
	}
	submit("first", servingRequest(t, ip, "beacon"))
	step(base.Blocked, 0)
	create("chomage.dev", "Machine", "beacon", obj{})
	create("chomage.dev", "Cluster", "harbor", obj{"id": "harbor", "accessFrom": "laptop", "secret": "s", "trustdToken": "t", "talosCA": "ca"})
	create("kubernetes.chomage.dev", "KubernetesConfiguration", "prod", obj{"version": "1.38.0", "credentials": "k8s", "podSubnets": []any{"10.244.0.0/16"}, "serviceSubnets": []any{"10.96.0.0/12"}})
	create("talos.chomage.dev", "TalosConfiguration", "worker", obj{"type": "worker", "cluster": "harbor", "kubernetes": "prod"})
	enrollment := obj{"configuration": "worker", "machine": "beacon", "network": obj{"member": "private"}}
	create("talos.chomage.dev", "TalosEnrollment", "node-1", enrollment)
	create("networking.chomage.dev", "Network", "lan", obj{"subnet": "10.68.0.0/24"})
	create("networking.chomage.dev", "NetworkMember", "laptop", obj{"network": "lan", "address": "10.68.0.1", "key": "client"})
	create("networking.chomage.dev", "NetworkMember", "private", obj{"network": "lan", "address": ip, "key": "host"})
	// No network status, credentials, Node readiness or kubelet HTTPS endpoint.
	step(base.Pending, 1)
	first, err := k.Resource(csrs).Get(ctx, "first", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var saved certificates.CertificateSigningRequest
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(first.Object, &saved); err != nil || len(saved.Status.Conditions) != 1 || saved.Status.Conditions[0].Type != certificates.CertificateApproved || saved.Status.Conditions[0].Status != "True" || len(saved.Status.Certificate) != 0 {
		t.Fatal("expected approval only", err)
	}
	unrelated := servingRequest(t, ip)
	unrelated.SignerName = certificates.KubeAPIServerClientKubeletSignerName
	submit("unrelated", unrelated)
	submit("denied", servingRequest(t, ip))
	denied, err := k.Resource(csrs).Get(ctx, "denied", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	denied.Object["status"] = obj{"conditions": []any{obj{"type": "Denied", "status": "True"}}}
	if _, err := k.Resource(csrs).Update(ctx, denied, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	step(base.Converged, 0)
	// An unrelated enrollment can arrive before its configuration.
	create("talos.chomage.dev", "TalosEnrollment", "other", obj{"machine": "quay", "configuration": "unavailable", "network": obj{"member": "quay-private"}})
	submit("renew", servingRequest(t, ip, "beacon"))
	step(base.Pending, 1)
	step(base.Converged, 0)
	// A replacement can reuse both the name and IP while an old CSR is pending.
	submit("stale", servingRequest(t, ip, "beacon"))
	if err := k.Resource(nodes).Delete(ctx, "beacon", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	node.SetUID("replacement")
	node.Object["metadata"].(obj)["creationTimestamp"] = "2026-02-01T10:05:00Z"
	if _, err := k.Resource(nodes).Create(ctx, node, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	step(base.Blocked, 0)
	if err := k.Resource(csrs).Delete(ctx, "stale", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	requested = "2026-02-01T10:06:00Z"
	submit("fresh", servingRequest(t, ip, "beacon"))
	step(base.Pending, 1)
	step(base.Converged, 0)
	submit("wrong", servingRequest(t, "10.68.0.3", "beacon"))
	step(base.Blocked, 0)
	node.Object["status"] = obj{"addresses": []any{obj{"type": "InternalIP", "address": "10.68.0.3"}}}
	if _, err := k.Resource(nodes).Update(ctx, node, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	step(base.Blocked, 0)
	node.Object["status"] = obj{"addresses": []any{obj{"type": "InternalIP", "address": ip}}}
	if _, err := k.Resource(nodes).Update(ctx, node, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	submit("ambiguous", servingRequest(t, ip))
	create("networking.chomage.dev", "NetworkMember", "other", obj{"network": "lan", "address": ip, "key": "other"})
	step(base.Blocked, 0)
	if err := api.Resource(schema.GroupVersionResource{Group: "networking.chomage.dev", Version: "v1", Resource: "networkmembers"}).Delete(ctx, "other", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	create("talos.chomage.dev", "TalosEnrollment", "duplicate", enrollment)
	step(base.Blocked, 0)
}
