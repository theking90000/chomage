// Package kubernetes maintains the KubernetesConfiguration definition and reads its declarations.
package kubernetes

import (
	"context"
	"embed"
	"fmt"
	"net/netip"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/version"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

func New() base.Reconciler { return resources.Definitions(definitions) }

var configurations = schema.GroupVersionResource{Group: "kubernetes.chomage.dev", Version: "v1", Resource: "kubernetesconfigurations"}

type Spec struct {
	Version        string   `json:"version"`
	PodSubnets     []string `json:"podSubnets"`
	ServiceSubnets []string `json:"serviceSubnets"`
	Credentials    string   `json:"credentials"`
}

// Current reads the declaration without decrypting credentials or dialing the target cluster.
func Current(ctx context.Context, name string) (Spec, resources.Revision, error) {
	var spec Spec
	rev, err := resources.ReadSpec(ctx, configurations, "KubernetesConfiguration", name, &spec)
	if err != nil {
		return Spec{}, resources.Revision{}, err
	}
	release, err := version.ParseSemantic(spec.Version)
	if err != nil || release.String() != spec.Version || release.PreRelease() != "" || release.BuildMetadata() != "" {
		return Spec{}, resources.Revision{}, fmt.Errorf("invalid version in KubernetesConfiguration %s", name)
	}
	if len(validation.IsDNS1123Subdomain(spec.Credentials)) != 0 {
		return Spec{}, resources.Revision{}, fmt.Errorf("invalid Credential reference in KubernetesConfiguration %s", name)
	}
	if !validSubnets(spec.PodSubnets, spec.ServiceSubnets) {
		return Spec{}, resources.Revision{}, fmt.Errorf("invalid or overlapping pod and service subnets in KubernetesConfiguration %s", name)
	}
	return spec, rev, nil
}

// For dual stack the first CIDR selects the primary family in both lists.
func validSubnets(pods, services []string) bool {
	if len(pods) == 0 || len(pods) > 2 || len(pods) != len(services) {
		return false
	}
	var firstIPv4 bool
	for i := range pods {
		pod, err := netip.ParsePrefix(pods[i])
		if err != nil || pod != pod.Masked() || pod.Addr().Is4In6() {
			return false
		}
		service, err := netip.ParsePrefix(services[i])
		if err != nil || service != service.Masked() || service.Addr().Is4In6() ||
			pod.Addr().Is4() != service.Addr().Is4() || pod.Overlaps(service) {
			return false
		}
		if i == 0 {
			firstIPv4 = pod.Addr().Is4()
		} else if pod.Addr().Is4() == firstIPv4 {
			return false
		}
	}
	return true
}
