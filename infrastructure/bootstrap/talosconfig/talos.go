// Package talosconfig generates and validates private Talos installation
// material entirely offline. It has no install, apply, bootstrap or reset path.
package talosconfig

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configpatcher"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	bundle "github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"
	yaml "go.yaml.in/yaml/v4"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/versions"
)

const (
	limit         = 1 << 20
	podSubnet     = "10.244.0.0/16"
	serviceSubnet = "10.96.0.0/12"
)

var (
	errTool     = errors.New("unsupported Talos version, expected " + versions.Talos)
	errRequest  = errors.New("invalid or incomplete Talos generation request")
	errInput    = errors.New("invalid, incomplete or expired Talos signing export")
	errNetwork  = errors.New("expected a scoped Talos network patch matching this node and role")
	errGenerate = errors.New("offline Talos generation failed")
	errVerify   = errors.New("generated Talos material failed identity or safety checks")
	errValidate = errors.New("generated machine configuration failed strict metal validation")
	wholeDisk   = regexp.MustCompile(`^/dev/((sd|vd|xvd)[a-z]{1,3}|nvme[0-9]+n[1-9][0-9]*|mmcblk[0-9]+)$`)
	image       = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(:[0-9]{1,5})?(/[a-z0-9][a-z0-9._-]*)+(:` + regexp.QuoteMeta(versions.Talos) + `)?@sha256:[a-f0-9]{64}$`)
	pods        = netip.MustParsePrefix(podSubnet)
	services    = netip.MustParsePrefix(serviceSubnet)
)

// Request describes one node. The caller must independently verify disk
// identity, inventory, installer provenance and authorization. Set MeshIP
// and the private patch from networking.Mesh.Render together, including on
// a new hub with no peers. Endpoint is the cluster's tunnel address in this
// mode. AdditionalSANs belong to this node. AdminIPv4 grants the operator
// access to both APIs on a control plane. A standalone host uses Link and
// AdminIPv4, leaving both IPv4 and Gateway4 unset for DHCP.
type Request struct {
	Name, Role, Hostname            string
	Disk, Installer                 string
	TalosVersion, KubernetesVersion string
	Endpoint, MeshIP                netip.Addr
	AdditionalSANs                  []netip.Addr
	Secrets, NetworkPatch           []byte
	NodeCount                       int
	Link                            string
	AdminIPv4, IPv4                 netip.Prefix
	Gateway4                        netip.Addr
	Resolvers                       []netip.Addr
	workerTrust                     instance.Trust
	uplinkMAC                       string
	// Only a verified control plane request can authorize a roaming operator.
	operatorKey          string
	meshHash             [32]byte
	nodeIPs, controlIPs  []string
	wireIngress          object
	additional           []object
	apiHosts             []object
	serviceAccountIssuer string
}

func hostAddress(a netip.Addr) bool {
	return coreapi.Address(a.String()) && !pods.Contains(a) && !services.Contains(a)
}

func (r Request) valid() bool {
	return len(r.Secrets) > 0 && len(r.Secrets) <= limit && r.validTarget()
}

func (r Request) validTarget() bool {
	if !coreapi.Name(r.Name) || !coreapi.Name(r.Hostname) || (r.Role != "controlplane" && r.Role != "worker") ||
		!hostAddress(r.Endpoint) || r.TalosVersion != versions.Talos || r.KubernetesVersion != versions.Kubernetes ||
		!wholeDisk.MatchString(r.Disk) ||
		len(r.Installer) > 512 || !image.MatchString(r.Installer) || strings.Contains(r.Installer, "..") ||
		r.NodeCount < 1 || r.NodeCount > 256 || len(r.AdditionalSANs) > 32 || len(r.NetworkPatch) > limit {
		return false
	}
	for _, a := range r.AdditionalSANs {
		if !coreapi.Address(a.String()) {
			return false
		}
	}
	if !r.MeshIP.IsValid() {
		return r.operatorKey == "" && r.NodeCount == 1 && r.Role == "controlplane" && r.Endpoint.Is4() && len(r.NetworkPatch) == 0 && validSingle(r)
	}
	if !r.MeshIP.Is4() || !r.MeshIP.IsPrivate() || !hostAddress(r.MeshIP) || !r.Endpoint.Is4() || !r.Endpoint.IsPrivate() ||
		len(r.NetworkPatch) == 0 || r.Link != "" || r.IPv4 != (netip.Prefix{}) || r.Gateway4.IsValid() || len(r.Resolvers) != 0 {
		return false
	}
	if r.AdminIPv4 != (netip.Prefix{}) && (r.Role != "controlplane" || !validAdmin(r.AdminIPv4) ||
		r.AdminIPv4.Contains(r.MeshIP) || slices.Contains(r.AdditionalSANs, r.AdminIPv4.Addr())) {
		return false
	}
	if r.operatorKey != "" && (r.Role != "controlplane" || !r.AdminIPv4.Addr().IsPrivate() ||
		r.Endpoint != r.MeshIP && r.meshHash == ([32]byte{}) || !networkplan.TunnelKey(r.operatorKey)) {
		return false
	}
	if r.NodeCount == 1 {
		return r.Role == "controlplane" && r.Endpoint == r.MeshIP && r.AdminIPv4.IsValid() &&
			(len(r.AdditionalSANs) == 0 || len(r.AdditionalSANs) == 1 && r.AdditionalSANs[0].Is4() && hostAddress(r.AdditionalSANs[0]) && r.AdditionalSANs[0] != r.MeshIP)
	}
	return r.Role == "controlplane" || r.MeshIP != r.Endpoint && !slices.Contains(r.AdditionalSANs, r.Endpoint)
}

func (r Request) sans() []string {
	var out []string
	// Each Talos API identifies its own host, even when it joins via
	// another control plane's private Kubernetes endpoint.
	if r.MeshIP.IsValid() {
		out = append(out, r.MeshIP.String())
	} else {
		out = append(out, r.Endpoint.String())
	}
	for _, a := range r.AdditionalSANs {
		out = append(out, a.String())
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// NewSecrets creates the signing bundle entirely in memory.
func NewSecrets(ctx context.Context, talosVersion string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if talosVersion != versions.Talos {
		return nil, errTool
	}
	contract, err := config.ParseContractFromVersion(versions.Talos)
	if err != nil {
		return nil, errTool
	}
	secrets, err := bundle.NewBundle(bundle.NewFixedClock(time.Now()), contract)
	if err != nil {
		return nil, errGenerate
	}
	out, err := yaml.Marshal(secrets)
	if err != nil || len(out) > limit {
		return nil, errGenerate
	}
	if _, err := parseSecrets(out); err != nil {
		clear(out)
		return nil, err
	}
	return out, nil
}

func (r Request) clusterEndpoint() string {
	if len(r.apiHosts) != 0 {
		return privateAPIURL
	}
	return "https://" + netip.AddrPortFrom(r.Endpoint, 6443).String()
}

func (r Request) generator() (*generate.Input, error) {
	contract, err := config.ParseContractFromVersion(versions.Talos)
	if err != nil {
		return nil, errTool
	}
	secrets := &bundle.Bundle{Clock: bundle.NewClock()}
	if yaml.Unmarshal(r.Secrets, secrets) != nil || secrets.Validate(contract) != nil {
		return nil, errInput
	}
	in, err := generate.NewInput(r.Name, r.clusterEndpoint(), strings.TrimPrefix(r.KubernetesVersion, "v"), generate.WithVersionContract(contract), generate.WithSecretsBundle(secrets), generate.WithInstallDisk(r.Disk), generate.WithInstallImage(r.Installer), generate.WithClusterDiscovery(!r.MeshIP.IsValid()))
	if err != nil {
		return nil, errGenerate
	}
	return in, nil
}

// The SDK accepts the installation platform through validation.RuntimeMode.
type metal struct{}

func (metal) String() string        { return "metal" }
func (metal) RequiresInstall() bool { return true }
func (metal) InContainer() bool     { return false }

// Generate returns one private configuration after strict offline metal
// validation. Only the control-plane role receives the signing keys.
func Generate(ctx context.Context, r Request) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !r.valid() {
		return nil, errRequest
	}
	s, err := parseSecrets(r.Secrets)
	if err != nil {
		return nil, err
	}
	remove, patch, err := patches(r)
	if err != nil {
		return nil, err
	}
	defer clear(patch)
	in, err := r.generator()
	if err != nil {
		return nil, err
	}
	role, err := machine.ParseType(r.Role)
	if err != nil {
		return nil, errRequest
	}
	cfg, err := in.Config(role)
	if err != nil {
		return nil, errGenerate
	}
	var edits []configpatcher.Patch
	for _, data := range [][]byte{remove, patch} {
		p, e := configpatcher.LoadPatch(data)
		if e != nil {
			return nil, errGenerate
		}
		edits = append(edits, p)
	}
	result, err := configpatcher.Apply(configpatcher.WithConfig(cfg), edits)
	if err != nil {
		return nil, errGenerate
	}
	out, err := result.Bytes()
	if err != nil || len(out) > limit {
		return nil, errGenerate
	}
	if !verifyMachine(out, r, s) {
		clear(out)
		return nil, errVerify
	}
	final, err := result.Config()
	if err == nil {
		_, err = final.ValidateAsClient(metal{}, validation.WithLocal(), validation.WithStrict())
	}
	if err != nil {
		clear(out)
		return nil, errValidate
	}
	return out, nil
}
