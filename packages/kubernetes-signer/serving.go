// Package kubernetessigner approves kubelet serving requests for the native Kubernetes signer.
package kubernetessigner

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	certificates "k8s.io/api/certificates/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/talosenrollment"
)

var nodes = core.SchemeGroupVersion.WithResource("nodes")
var csrs = certificates.SchemeGroupVersion.WithResource("certificatesigningrequests")

const servingFilter = "spec.signerName=" + certificates.KubeletServingSignerName

func Watches() []controller.Watch {
	return []controller.Watch{{Resource: csrs, FieldSelector: servingFilter}}
}

// New approves only the serving identity declared
// for a registered node. The native signer owns issuance and the private
// key stays on the kubelet.
func New() base.Reconciler {
	return kubernetes.Reconciler(reconcileServing)
}

func reconcileServing(ctx context.Context, k dynamic.Interface) (base.Result, error) {
	api := k.Resource(csrs)
	list, err := api.List(ctx, metav1.ListOptions{FieldSelector: servingFilter})
	if err != nil {
		return base.Result{}, err
	}
	var results []base.Result
	var errs []error
	for i := range list.Items {
		obj := &list.Items[i]
		var csr certificates.CertificateSigningRequest
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &csr); err != nil {
			return base.Result{}, err
		}
		if csr.Spec.SignerName != certificates.KubeletServingSignerName || csr.DeletionTimestamp != nil ||
			len(csr.Status.Certificate) > 0 || len(csr.Status.Conditions) > 0 {
			continue
		}
		name, ip, ok := servingIdentity(csr.Spec)
		if !ok || csr.UID == "" || csr.ResourceVersion == "" {
			results = append(results, base.Result{State: base.Blocked, Message: "CSR/" + csr.Name + ": unexpected kubelet serving request"})
			continue
		}
		if err := verifyServingNode(ctx, k, name, ip, csr.CreationTimestamp); err != nil {
			results = append(results, base.Result{State: base.Blocked, Message: fmt.Sprintf("CSR/%s: %v", csr.Name, err)})
			continue
		}
		// Update the approval subresource with the observed resourceVersion.
		// Concurrent decisions conflict and are observed again on the next pass.
		now := time.Now().UTC().Format(time.RFC3339)
		obj.Object["status"] = map[string]any{"conditions": []any{map[string]any{
			"type": "Approved", "status": "True", "reason": "ChomageKubeletServing",
			"message":        "Kubelet identity matches the enrolled machine and WireGuard address",
			"lastUpdateTime": now, "lastTransitionTime": now,
		}}}
		if _, err := api.Update(ctx, obj, metav1.UpdateOptions{}, "approval"); err != nil {
			errs = append(errs, fmt.Errorf("approve CSR/%s: %w", csr.Name, err))
			continue
		}
		results = append(results, base.Result{State: base.Pending, Message: "verify approval of CSR/" + csr.Name})
	}
	return compose.Merge(results...), errors.Join(errs...)
}

func verifyServingNode(ctx context.Context, k dynamic.Interface, name string, ip netip.Addr, requested metav1.Time) error {
	node, err := k.Resource(nodes).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	var current core.Node
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(node.Object, &current); err != nil {
		return err
	}
	if requested.IsZero() || current.CreationTimestamp.IsZero() || requested.Before(&current.CreationTimestamp) {
		return fmt.Errorf("cannot establish that the request belongs to the current Node/%s", name)
	}
	expected := core.NodeAddress{Type: core.NodeInternalIP, Address: ip.String()}
	if current.DeletionTimestamp != nil || !slices.Contains(current.Status.Addresses, expected) {
		return fmt.Errorf("requested address differs from Node/%s", name)
	}
	declared, err := talosenrollment.KubeletAddress(ctx, name)
	if err != nil {
		return err
	}
	if declared != ip {
		return fmt.Errorf("requested address differs from the declared address of Machine/%s", name)
	}
	return nil
}

// Match the kubelet's own CSR template. Chomage selects one private IPv4
// address on wg0. Neither extra IPs nor aliases are authorized by enrollment.
func servingIdentity(spec certificates.CertificateSigningRequestSpec) (string, netip.Addr, bool) {
	name, ok := strings.CutPrefix(spec.Username, "system:node:")
	if !ok || len(validation.IsDNS1123Subdomain(name)) != 0 || !slices.Contains(spec.Groups, "system:nodes") {
		return "", netip.Addr{}, false
	}
	usages := spec.Usages
	if len(usages) < 2 || len(usages) > 3 ||
		!slices.Contains(usages, certificates.UsageDigitalSignature) || !slices.Contains(usages, certificates.UsageServerAuth) ||
		len(usages) == 3 && !slices.Contains(usages, certificates.UsageKeyEncipherment) {
		return "", netip.Addr{}, false
	}
	block, rest := pem.Decode(spec.Request)
	if block == nil || block.Type != "CERTIFICATE REQUEST" || len(bytes.TrimSpace(rest)) != 0 {
		return "", netip.Addr{}, false
	}
	req, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || req.CheckSignature() != nil || req.Subject.CommonName != spec.Username ||
		!slices.Equal(req.Subject.Organization, []string{"system:nodes"}) || len(req.Subject.Names) != 2 ||
		len(req.Extensions) != 1 || len(req.IPAddresses) != 1 || len(req.EmailAddresses) != 0 || len(req.URIs) != 0 ||
		len(req.DNSNames) > 0 && !slices.Equal(req.DNSNames, []string{name}) {
		return "", netip.Addr{}, false
	}
	// x509 ignores unsupported GeneralName types. Count the encoded names
	// as well, so no additional name can silently pass the allowlist.
	var names []asn1.RawValue
	if rest, err := asn1.Unmarshal(req.Extensions[0].Value, &names); err != nil || len(rest) != 0 || len(names) != 1+len(req.DNSNames) {
		return "", netip.Addr{}, false
	}
	ip, ok := netip.AddrFromSlice(req.IPAddresses[0])
	return name, ip, ok && ip.Is4() && ip.IsPrivate()
}
