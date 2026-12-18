// Package talosconfig generates and validates private Talos installation
// material entirely offline. It has no install, apply, bootstrap or reset path.
package talosconfig

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/theking90000/chomage/configuration/intent"
)

const (
	Version       = "v1.14.8"
	limit         = 1 << 20
	podSubnet     = "10.244.0.0/16"
	serviceSubnet = "10.96.0.0/12"
)

var (
	errTool     = errors.New("expected a matching local talosctl v1.14.8")
	errRequest  = errors.New("invalid or incomplete Talos generation request")
	errInput    = errors.New("invalid, incomplete or expired Talos signing export")
	errNetwork  = errors.New("expected a scoped Talos network patch matching this node and role")
	errPrivate  = errors.New("cannot establish private in-memory input")
	errGenerate = errors.New("offline Talos generation failed")
	errVerify   = errors.New("generated Talos material failed identity or safety checks")
	errValidate = errors.New("generated machine configuration failed strict metal validation")
	wholeDisk   = regexp.MustCompile(`^/dev/((sd|vd|xvd)[a-z]{1,3}|nvme[0-9]+n[1-9][0-9]*|mmcblk[0-9]+)$`)
	image       = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(:[0-9]{1,5})?(/[a-z0-9][a-z0-9._-]*)+(:v1\.14\.8)?@sha256:[a-f0-9]{64}$`)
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
	workerTrust                     intent.Trust
	// Only a verified hub request can authorize a roaming operator.
	operatorKey string
}

func hostAddress(a netip.Addr) bool {
	return intent.Address(a.String()) && !pods.Contains(a) && !services.Contains(a)
}

func (r Request) valid() bool {
	return len(r.Secrets) > 0 && len(r.Secrets) <= limit && r.validTarget()
}

func (r Request) validTarget() bool {
	if !intent.Name(r.Name) || !intent.Name(r.Hostname) || (r.Role != "controlplane" && r.Role != "worker") ||
		!hostAddress(r.Endpoint) || r.TalosVersion != Version || !intent.Version(r.KubernetesVersion) ||
		!strings.HasPrefix(r.KubernetesVersion, "v1.") || !wholeDisk.MatchString(r.Disk) ||
		len(r.Installer) > 512 || !image.MatchString(r.Installer) || strings.Contains(r.Installer, "..") ||
		r.NodeCount < 1 || r.NodeCount > 256 || len(r.AdditionalSANs) > 32 || len(r.NetworkPatch) > limit {
		return false
	}
	for _, a := range r.AdditionalSANs {
		if !intent.Address(a.String()) {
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
		r.Endpoint != r.MeshIP || !intent.TunnelKey(r.operatorKey)) {
		return false
	}
	if r.NodeCount == 1 {
		return r.Role == "controlplane" && r.Endpoint == r.MeshIP && r.AdminIPv4.IsValid() &&
			len(r.AdditionalSANs) == 1 && r.AdditionalSANs[0].Is4() && hostAddress(r.AdditionalSANs[0]) && r.AdditionalSANs[0] != r.MeshIP
	}
	return r.Role == "controlplane" || r.MeshIP != r.Endpoint && !slices.Contains(r.AdditionalSANs, r.Endpoint)
}

func (r Request) sans() []string {
	var out []string
	// A worker's trustd CSR is for its own Talos API, never the hub.
	if r.Role == "controlplane" {
		out = append(out, r.Endpoint.String())
	}
	if r.MeshIP.IsValid() {
		out = append(out, r.MeshIP.String())
	}
	for _, a := range r.AdditionalSANs {
		out = append(out, a.String())
	}
	slices.Sort(out)
	return slices.Compact(out)
}

type bounded struct{ bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if len(p) > limit-b.Len() {
		return 0, errGenerate
	}
	return b.Buffer.Write(p)
}

// Each descriptor holds a single immutable input and is closed after the
// child exits. No named path or generated credential enters argv.
func input(data []byte) (*os.File, error) {
	fd, err := unix.MemfdCreate("talos-input", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, errPrivate
	}
	f := os.NewFile(uintptr(fd), "talos-input")
	if _, err = f.Write(data); err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err == nil {
		_, err = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL)
	}
	if err != nil {
		_ = f.Close()
		return nil, errPrivate
	}
	return f, nil
}

type tool string

func (binary tool) run(ctx context.Context, stdin []byte, descriptors [][]byte, failure error, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, string(binary), args...)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=/nonexistent", "XDG_CONFIG_HOME=/nonexistent", "PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(stdin)
	for _, data := range descriptors {
		f, err := input(data)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		cmd.ExtraFiles = append(cmd.ExtraFiles, f)
	}
	// Talos parse errors can include the complete input. Never propagate
	// stdout, stderr or an exec.ExitError to the caller on failure.
	var out bounded
	// Hide bytes.Buffer.ReadFrom so io.Copy cannot bypass the write limit.
	cmd.Stdout = struct{ io.Writer }{&out}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		clear(out.Bytes())
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, failure
	}
	return out.Bytes(), nil
}

func local(ctx context.Context, version string) (tool, error) {
	if version != Version {
		return "", errTool
	}
	path, err := exec.LookPath("talosctl")
	if err != nil || !strings.HasPrefix(path, "/") {
		return "", errTool
	}
	binary := tool(path)
	info, err := binary.run(ctx, nil, nil, errTool, "version", "--client")
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(info), "\n") {
		p := strings.Fields(line)
		if len(p) == 2 && p[0] == "Tag:" && p[1] == Version {
			return binary, nil
		}
	}
	return "", errTool
}

// NewSecrets returns an independent native Talos cluster secrets export.
// Generate it once for a new cluster. The caller owns custody and zeroization.
func NewSecrets(ctx context.Context, talosVersion string) ([]byte, error) {
	binary, err := local(ctx, talosVersion)
	if err != nil {
		return nil, err
	}
	out, err := binary.run(ctx, nil, nil, errGenerate, "gen", "secrets", "--talos-version", Version, "--output-file", "-")
	if err != nil {
		return nil, err
	}
	if _, err := parseSecrets(out); err != nil {
		clear(out)
		return nil, err
	}
	return out, nil
}

func (r Request) clusterEndpoint() string {
	return "https://" + netip.AddrPortFrom(r.Endpoint, 6443).String()
}

func (r Request) args(role string) []string {
	args := []string{"gen", "config", r.Name, r.clusterEndpoint(),
		"--talos-version", Version, "--kubernetes-version", strings.TrimPrefix(r.KubernetesVersion, "v"),
		"--output-types", role, "--output", "-", "--with-docs=false", "--with-examples=false",
		"--with-secrets", "/proc/self/fd/3"}
	if r.MeshIP.IsValid() {
		// KubePrism and trustd both consume discovered control-plane
		// addresses, including their physical uplinks. Use the static hub.
		args = append(args, "--with-cluster-discovery=false")
	}
	return args
}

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
	binary, err := local(ctx, r.TalosVersion)
	if err != nil {
		return nil, err
	}
	args := append(r.args(r.Role), "--install-disk", r.Disk, "--install-image", r.Installer,
		"--config-patch", "@/proc/self/fd/4", "--config-patch", "@/dev/stdin")
	out, err := binary.run(ctx, patch, [][]byte{r.Secrets, remove}, errGenerate, args...)
	if err != nil {
		return nil, err
	}
	if !verifyMachine(out, r, s) {
		clear(out)
		return nil, errVerify
	}
	status, err := binary.run(ctx, out, nil, errValidate, "validate", "--config", "/dev/stdin", "--strict", "--mode", "metal")
	clear(status)
	if err != nil {
		clear(out)
		return nil, err
	}
	return out, nil
}
