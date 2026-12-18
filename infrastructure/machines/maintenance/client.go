// Package maintenance verifies a pinned Talos maintenance endpoint and
// supports a single explicitly authorized installation request. It never
// discovers a certificate fingerprint or retries an installation.
package maintenance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

var (
	ErrRequest          = errors.New("invalid maintenance target, checkpoint or console fingerprint")
	ErrTool             = errors.New("matching local talosctl required")
	ErrObservation      = errors.New("maintenance evidence missing, inaccessible or malformed")
	ErrIdentity         = errors.New("maintenance observation does not match the pinned machine")
	ErrUnsafe           = errors.New("unsafe Talos maintenance state")
	ErrConfiguration    = errors.New("machine configuration does not match this installation")
	ErrApplyUnconfirmed = errors.New("installation may have started, verify independently before any further action")
)

// Facts is returned only after all checks succeed. The ingress check covers
// the chain published by Talos. It is not an external network reachability test.
type Facts struct {
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Arch         string          `json:"arch"`
	BootID       string          `json:"bootID"`
	Identity     intent.Identity `json:"identity"`
	Link         string          `json:"link"`
	Address      string          `json:"address"`
	PrefixLength int             `json:"prefixLength"`
	Gateway      string          `json:"gateway"`
	AdminIPv4    string          `json:"adminIPv4"`
	Partitions   int             `json:"partitions"`
}

// Inspect accepts only the base64 SHA-256 SPKI digest independently verified
// at the current guest's console. Do not populate it from a network probe.
func Inspect(ctx context.Context, c intent.Config, consoleSPKI string) (Facts, error) {
	return inspect(ctx, c, consoleSPKI, local)
}

// Apply is destructive to the selected disk, including with wipe=false.
// The caller owns authorization, an exclusive installation window and the
// durable installing checkpoint. Supply only freshly generated, validated
// talosconfig.Generate output. The caller retains ownership of machineConfig.
// Nil means the API acknowledged this one request, not that Talos has booted.
// Never automatically retry, especially after ErrApplyUnconfirmed.
func Apply(ctx context.Context, c intent.Config, consoleSPKI string, machineConfig []byte) error {
	return apply(ctx, c, consoleSPKI, machineConfig, local, verifyPayload)
}

// open has already checked the role, checkpoint and full network. Never
// try one verifier after the other rejects a configuration.
func verifyPayload(c intent.Config, installer string, raw []byte) error {
	if c.Cluster.Trust.Joining != "" {
		return talosconfig.VerifyWorker(c, installer, raw)
	}
	return talosconfig.VerifySingle(c, installer, raw)
}

type command func(context.Context, []byte, ...string) (stdout, stderr []byte, err error)
type factory func() (command, error)
type verifyConfig func(intent.Config, string, []byte) error

type client struct {
	target     intent.Machine
	name, spki string
	run        command
}

func open(ctx context.Context, c intent.Config, pin string, makeCommand factory) (client, error) {
	trust := c.Cluster.Trust
	if trust.Pending != intent.Booting && trust.Pending != intent.Installing ||
		c.Cluster.Talos != artifacts.Version || len(pin) != base64.StdEncoding.EncodedLen(sha256.Size) {
		return client{}, ErrRequest
	}
	digest, err := base64.StdEncoding.Strict().DecodeString(pin)
	if err != nil || len(digest) != sha256.Size || bytes.Equal(digest, make([]byte, sha256.Size)) || base64.StdEncoding.EncodeToString(digest) != pin {
		return client{}, ErrRequest
	}
	// TunnelMesh validates the full inventory before projecting enrolled
	// members. A waiting declaration cannot authorize an installation.
	if c.Tunnel != nil {
		if _, err := talosconfig.TunnelMesh(c); err != nil {
			return client{}, ErrRequest
		}
	} else if c.ValidateCredentials() != nil {
		return client{}, ErrRequest
	}
	name := c.InstallTarget()
	m := c.Machines[name]
	if trust.Joining == "" {
		if trust.SystemUID != "" || m.Role != "controlplane" || len(c.Enrolled().Machines) != 1 {
			return client{}, ErrRequest
		}
	} else if !intent.UUID(trust.SystemUID) || trust.Joining != name || c.Tunnel == nil || m.Role != "worker" {
		return client{}, ErrRequest
	}
	if m.Provisioning == nil || !netip.MustParseAddr(m.Address).Is4() ||
		m.Provisioning.AdminIPv4 == m.Address+"/32" || m.Arch == "amd64" && m.Firmware != "bios" ||
		slices.Contains(trustedLinks, m.Provisioning.Link) {
		return client{}, ErrRequest
	}
	provisioning := *m.Provisioning
	m.Provisioning = &provisioning
	if err := ctx.Err(); err != nil {
		return client{}, err
	}
	run, err := makeCommand()
	if err != nil {
		return client{}, ErrTool
	}
	out, diag, err := run(ctx, nil, "version", "--client", "--short")
	if err != nil || len(diag) != 0 || string(out) != "Client:\nTalos "+artifacts.Version+"\n" {
		return client{}, errors.Join(ErrTool, ctx.Err())
	}
	return client{target: m, name: name, spki: pin, run: run}, nil
}

func inspect(ctx context.Context, c intent.Config, pin string, makeCommand factory) (Facts, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cl, err := open(ctx, c, pin, makeCommand)
	if err != nil {
		return Facts{}, err
	}
	return cl.observe(ctx)
}

func apply(ctx context.Context, c intent.Config, pin string, raw []byte, makeCommand factory, verify verifyConfig) error {
	if c.Cluster.Trust.Pending != intent.Installing {
		return ErrRequest
	}
	if len(raw) == 0 || len(raw) > intent.MaxDocument {
		return ErrConfiguration
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cl, err := open(ctx, c, pin, makeCommand)
	if err != nil {
		return err
	}
	release, err := artifacts.Select(c.Cluster.Talos, cl.target.Arch)
	if err != nil {
		return ErrRequest
	}
	// Keep the verified bytes stable until the single child process exits.
	data := bytes.Clone(raw)
	defer clear(data)
	if verify(c, release.Installer, data) != nil {
		return ErrConfiguration
	}
	if _, err := cl.observe(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	out, diag, err := cl.run(ctx, data, cl.args("apply-config", "--mode", "auto", "--file", "/dev/stdin")...)
	defer clear(out)
	defer clear(diag)
	// v1.14.8 writes its mode acknowledgement to stderr. Any other result
	// may be a post-acceptance failure. Do not echo it or issue a second RPC.
	if err != nil || ctx.Err() != nil || len(out) != 0 || !bytes.Equal(diag, []byte("Applied configuration without a reboot\n")) {
		return errors.Join(ErrApplyUnconfirmed, ctx.Err())
	}
	return nil
}

// The maintenance factory dials the node directly. Set both selectors to one
// canonical IP and always provide exactly one independently supplied pin.
func (cl client) args(args ...string) []string {
	return append(args, "--talosconfig", "/dev/null", "--nodes", cl.target.Address, "--endpoints", cl.target.Address,
		"--insecure", "--cert-fingerprint", cl.spki)
}

func (cl client) read(ctx context.Context, what string, args ...string) ([]object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, diag, err := cl.run(ctx, nil, cl.args(args...)...)
	if err != nil || len(diag) != 0 || ctx.Err() != nil {
		return nil, errors.Join(fmt.Errorf("%w, %s", ErrObservation, what), ctx.Err())
	}
	data, err := decode(out)
	if err != nil {
		return nil, fmt.Errorf("%w, %s", ErrObservation, what)
	}
	return data, nil
}

const outputLimit = 1 << 20

type capture struct {
	data      bytes.Buffer
	remaining int
}

func (w *capture) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, ErrObservation
	}
	w.remaining -= len(p)
	return w.data.Write(p)
}

func local() (command, error) {
	bin, err := exec.LookPath("talosctl")
	if err != nil || !filepath.IsAbs(bin) {
		return nil, ErrTool
	}
	return func(ctx context.Context, input []byte, args ...string) ([]byte, []byte, error) {
		timeout := 12 * time.Second
		if input != nil {
			timeout = 30 * time.Second
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = "/"
		cmd.WaitDelay = time.Second
		cmd.Env = []string{"HOME=/nonexistent", "XDG_CONFIG_HOME=/nonexistent", "TALOSCONFIG=/dev/null", "PATH=/usr/bin:/bin", "LC_ALL=C"}
		if input != nil {
			cmd.Stdin = bytes.NewReader(input)
		}
		out, diag := capture{remaining: outputLimit}, capture{remaining: 32 << 10}
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		return out.data.Bytes(), diag.data.Bytes(), errors.Join(err, ctx.Err())
	}, nil
}
