package talos_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"go.yaml.in/yaml/v4"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/etcd"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/packages/talos"
)

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestCurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	_, err := host.Reconcile(server.WithChild(t.Context(), compose.Group{
		credentials.New(), talos.New(), etcd.New(), kubernetes.New(), &inv,
	}))
	check(err)
	api, err := resources.ClientFromContext(inv.ctx)
	check(err)
	type object = map[string]any
	create := func(group, kind, name string, spec object) {
		t.Helper()
		gvr := schema.GroupVersionResource{Group: group, Version: "v1", Resource: strings.ToLower(kind) + "s"}
		_, err := api.Resource(gvr).Create(inv.ctx, &unstructured.Unstructured{Object: object{
			"apiVersion": gvr.GroupVersion().String(), "kind": kind, "metadata": object{"name": name}, "spec": spec,
		}}, metav1.CreateOptions{})
		check(err)
	}
	id, err := age.GenerateHybridIdentity()
	check(err)
	ctx := credentials.WithIdentities(inv.ctx, id)
	credential := func(name string, value any) {
		t.Helper()
		data, err := yaml.Dump(value)
		check(err)
		sealed, err := cryptography.Encrypt(data, id.Recipient())
		check(err)
		create("credentials.chomage.dev", "Credential", name, object{"encrypted": base64.StdEncoding.EncodeToString(sealed)})
	}
	b, err := secrets.NewBundle(secrets.NewClock(), config.TalosVersion1_15, secrets.WithECDSAServiceAccountKey())
	check(err)
	credential("os", b.Certs.OS)
	credential("secret", b.Cluster.Secret)
	credential("trustd", b.TrustdInfo.Token)
	credential("etcd", b.Certs.Etcd)
	kube := object{
		"certs":   object{"k8s": b.Certs.K8s, "k8saggregator": b.Certs.K8sAggregator, "k8sserviceaccount": b.Certs.K8sServiceAccount},
		"secrets": b.Secrets,
	}
	credential("kubernetes", kube)
	create("chomage.dev", "Cluster", "harbor", object{"id": b.Cluster.ID, "secret": "secret", "trustdToken": "trustd", "talosCA": "os", "accessFrom": "laptop"})
	create("etcd.chomage.dev", "EtcdConfiguration", "production", object{"ca": "etcd"})
	settings := object{
		"version": "1.38.0", "podSubnets": []any{"10.32.0.0/16"}, "serviceSubnets": []any{"10.64.0.0/16"}, "credentials": "kubernetes",
	}
	create("kubernetes.chomage.dev", "KubernetesConfiguration", "production", settings)
	create("talos.chomage.dev", "TalosConfiguration", "control", object{"cluster": "harbor", "type": "controlplane", "etcd": "production", "kubernetes": "production"})
	create("talos.chomage.dev", "TalosConfiguration", "worker", object{"cluster": "harbor", "type": "worker", "kubernetes": "production"})
	create("talos.chomage.dev", "TalosConfiguration", "store", object{"cluster": "harbor", "type": "controlplane", "etcd": "production"})

	spec, err := talos.LookupConfiguration(inv.ctx, "control")
	check(err)
	if spec.Etcd != "production" || spec.Kubernetes != "production" {
		t.Fatal("lost configuration references")
	}
	admin, err := talos.KubernetesClientTLS(ctx, spec.Kubernetes, time.Minute)
	check(err)
	leaf := admin.Certificates[0].Leaf
	ca, err := b.Certs.K8s.GetCert()
	check(err)
	if leaf.CheckSignatureFrom(ca) != nil || leaf.NotAfter.After(time.Now().Add(time.Minute)) ||
		leaf.NotAfter.After(ca.NotAfter) || leaf.Subject.CommonName != "admin" ||
		strings.Join(leaf.Subject.Organization, ",") != "system:masters" || admin.ServerName != "kubernetes.default.svc" {
		t.Fatal("expected a short-lived Kubernetes admin certificate from the selected CA")
	}
	if data, err := talos.Current(inv.ctx, "worker"); err == nil || len(data) != 0 {
		t.Fatal("rendered without a decryption identity")
	}
	read := func(name string) ([]byte, config.Provider) {
		t.Helper()
		data, err := talos.Current(ctx, name)
		check(err)
		t.Cleanup(func() { clear(data) })
		cfg, err := configloader.NewFromBytes(data)
		check(err)
		return data, cfg
	}
	_, store := read("store")
	if store.EtcdMemberConfig() == nil || store.K8sClusterConfig() != nil {
		t.Fatal("etcd-only configuration changed")
	}
	data, control := read("control")
	access := control.K8sTalosAPIAccessConfig()
	if access == nil || !slices.Equal(access.AllowedRoles(), []string{"os:admin"}) ||
		!slices.Equal(access.AllowedKubernetesNamespaces(), []string{"chomage-system"}) {
		t.Fatal("unexpected operator Talos access policy")
	}
	const taint = "node-role.kubernetes.io/control-plane"
	if _, found := control.K8sNodeConfig().Taints()[taint]; found {
		t.Fatal("control planes should allow scheduling by default")
	}
	settings["allowSchedulingOnControlPlanes"] = false
	create("kubernetes.chomage.dev", "KubernetesConfiguration", "dedicated", settings)
	create("talos.chomage.dev", "TalosConfiguration", "dedicated", object{"cluster": "harbor", "type": "controlplane", "etcd": "production", "kubernetes": "dedicated"})
	_, dedicated := read("dedicated")
	if dedicated.K8sNodeConfig().Taints()[taint] != "NoSchedule" {
		t.Fatal("dedicated control plane missing NoSchedule taint")
	}
	delete(settings, "allowSchedulingOnControlPlanes")
	again, _ := read("control")
	if !bytes.Equal(data, again) {
		t.Fatal("unchanged declarations produced different machine configurations")
	}
	if !bytes.Equal(control.EtcdCAConfig().IssuingCA().Key, b.Certs.Etcd.Key) ||
		!bytes.Equal(control.K8sAPIServerCAConfig().IssuingCA().Key, b.Certs.K8s.Key) ||
		!bytes.Equal(control.K8sServiceAccountConfig().IssuingKey().Key, b.Certs.K8sServiceAccount.Key) ||
		!bytes.Contains(data, []byte(b.Secrets.SecretboxEncryptionSecret)) {
		t.Fatal("control plane did not use the supplied secrets")
	}
	workerData, worker := read("worker")
	if worker.K8sTalosAPIAccessConfig() != nil || store.K8sTalosAPIAccessConfig() != nil {
		t.Fatal("Talos ServiceAccounts enabled outside a Kubernetes control plane")
	}
	if worker.EtcdCAConfig() != nil || worker.K8sAPIServerCAConfig().IssuingCA() != nil ||
		worker.K8sServiceAccountConfig() != nil || worker.K8sAggregatorCAConfig() != nil ||
		bytes.Contains(workerData, []byte("PRIVATE KEY")) || bytes.Contains(workerData, []byte(b.Secrets.SecretboxEncryptionSecret)) ||
		!bytes.Contains(workerData, []byte(b.Secrets.BootstrapToken)) {
		t.Fatal("worker credential boundary violated")
	}
	for _, cfg := range []config.Provider{control, worker} {
		prism, network := cfg.K8sKubePrismConfig(), cfg.K8sNetworkConfig()
		if cfg.K8sKubeletConfig().ExtraConfig()["serverTLSBootstrap"] != true || cfg.K8sClusterConfig().ClusterName() != "harbor" || cfg.K8sClusterConfig().ClusterEndpoint().String() != "https://api.chomage.invalid:6443" ||
			prism.Port() != 7445 || !prism.ReadinessCheckEnabled() || network.PodCIDRs()[0].String() != "10.32.0.0/16" ||
			network.ServiceCIDRs()[0].String() != "10.64.0.0/16" || !strings.HasSuffix(cfg.K8sKubeletConfig().Image(), ":v1.38.0") {
			t.Fatal("missing shared Kubernetes settings")
		}
	}

	// Even a worker must reject a damaged bundle. A Talos API client only
	// needs the OS authority and can still inspect the affected machine.
	b.Secrets.SecretboxEncryptionSecret = "invalid-sensitive-value"
	credential("damaged", kube)
	settings["credentials"] = "damaged"
	create("kubernetes.chomage.dev", "KubernetesConfiguration", "damaged", settings)
	settings["credentials"] = "kubernetes"
	settings["serviceSubnets"] = settings["podSubnets"]
	create("kubernetes.chomage.dev", "KubernetesConfiguration", "overlap", settings)
	for _, name := range []string{"missing", "damaged", "overlap"} {
		create("talos.chomage.dev", "TalosConfiguration", name, object{"cluster": "harbor", "type": "worker", "kubernetes": name})
		data, err := talos.Current(ctx, name)
		if err == nil || len(data) != 0 || strings.Contains(err.Error(), b.Secrets.SecretboxEncryptionSecret) {
			t.Errorf("%s input did not fail cleanly", name)
		}
	}
	_, err = talos.ClientTLS(ctx, "missing", "10.68.0.1", time.Minute)
	check(err)
}
