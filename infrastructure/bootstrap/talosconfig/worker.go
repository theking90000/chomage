package talosconfig

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"reflect"
	"time"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// A worker receives the public CA certificate alone. Require a canonical
// single block so the accepted certificate cannot hide other material.
func workerCA(raw []byte, pin string) bool {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 ||
		!bytes.Equal(raw, pem.EncodeToMemory(block)) {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	now := time.Now()
	return err == nil && cert.IsCA && cert.KeyUsage&x509.KeyUsageCertSign != 0 &&
		bytes.Equal(cert.RawIssuer, cert.RawSubject) && cert.CheckSignatureFrom(cert) == nil &&
		!now.Before(cert.NotBefore) && now.Before(cert.NotAfter) &&
		fmt.Sprintf("sha256:%x", sha256.Sum256(cert.Raw)) == pin
}

// targetDocuments has already checked the complete expected network,
// installer, disk, host, role and SANs. Pin every remaining field of the
// native worker configuration. In particular there are no arbitrary
// labels, taints, volumes, extra arguments, control plane keys or etcd.
func verifyWorkerDocuments(docs map[string]object, r Request, trust instance.Trust) bool {
	root := docs[""]
	machine, _ := root["machine"].(object)
	cluster, _ := root["cluster"].(object)
	ca, _ := machine["ca"].(object)
	if r.Role != "worker" || !only(root, "version", "debug", "persist", "machine", "cluster") ||
		root["debug"] != false || root["persist"] != true ||
		!reflect.DeepEqual(machine["features"], object{"diskQuotaSupport": true}) ||
		!only(cluster, "token") || !token.MatchString(text(cluster, "token")) || !token.MatchString(text(machine, "token")) ||
		text(machine, "token") == text(cluster, "token") || !only(ca, "crt", "key") || ca["key"] != "" {
		return false
	}
	os, err := base64.StdEncoding.Strict().DecodeString(text(ca, "crt"))
	defer clear(os)
	if err != nil || base64.StdEncoding.EncodeToString(os) != text(ca, "crt") || !workerCA(os, trust.TalosCA) {
		return false
	}
	kube := docs["KubeAPIServerCAConfig"]
	accepted := list(kube, "acceptedCAs")
	if !only(kube, "apiVersion", "kind", "acceptedCAs") || len(accepted) != 1 {
		return false
	}
	pemCA, _ := accepted[0].(string)
	if !workerCA([]byte(pemCA), trust.KubernetesCA) {
		return false
	}
	id := docs["DiscoveryIdentityConfig"]
	if !only(id, "apiVersion", "kind", "clusterID", "clusterSecret") ||
		!random32(text(id, "clusterID")) || !random32(text(id, "clusterSecret")) ||
		text(id, "clusterID") == text(id, "clusterSecret") {
		return false
	}
	return only(docs["HostnameConfig"], "apiVersion", "kind", "hostname") &&
		only(docs["KubeNodeConfig"], "apiVersion", "kind", "nodeIP") &&
		text(docs["KubeletConfig"], "image") == "ghcr.io/siderolabs/kubelet:"+r.KubernetesVersion &&
		docs["KubeletConfig"]["defaultRuntimeSeccompProfileEnabled"] == true &&
		reflect.DeepEqual(docs["VolumeConfig/EPHEMERAL"], kind("VolumeConfig", object{"name": "EPHEMERAL", "mount": object{"secure": true}})) &&
		reflect.DeepEqual(docs["FilesystemTrimConfig"], kind("FilesystemTrimConfig", object{"interval": "168h0m0s"})) &&
		reflect.DeepEqual(docs["SecurityProfileConfig"], kind("SecurityProfileConfig", object{"workloadIsolation": true}))
}
