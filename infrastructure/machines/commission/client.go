package commission

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

type session struct {
	ctx     context.Context
	m       enrollment
	binding binding
	talos   func(...string) ([]byte, error)
	kube    func(string) ([]byte, error)
	close   func()
}

func private(dir string) ([]byte, []byte, error) {
	path, err := filepath.EvalSymlinks(dir)
	if err != nil || !filepath.IsAbs(dir) || path != dir {
		return nil, nil, ErrProfile
	}
	fd, err := unix.Open(dir, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, ErrProfile
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&07777 != 0700 || int(st.Uid) != os.Geteuid() {
		return nil, nil, ErrProfile
	}
	read := func(name string) ([]byte, error) {
		n, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, ErrProfile
		}
		f := os.NewFile(uintptr(n), name)
		defer f.Close()
		if unix.Fstat(n, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != os.Geteuid() ||
			st.Nlink != 1 || (st.Mode&07777 != 0600 && st.Mode&07777 != 0400) || st.Size < 1 || st.Size > intent.MaxDocument {
			return nil, ErrProfile
		}
		b, err := io.ReadAll(io.LimitReader(f, intent.MaxDocument+1))
		if err != nil || int64(len(b)) != st.Size {
			clear(b)
			return nil, ErrProfile
		}
		return b, nil
	}
	t, err := read("talosconfig")
	if err != nil {
		return nil, nil, err
	}
	k, err := read("kubeconfig")
	if err != nil {
		clear(t)
		return nil, nil, err
	}
	return t, k, nil
}

// Require the two single-purpose clients issued at installation. The shared
// verifier checks both trust anchors, chains, key pairs and API endpoints.
func profiles(c intent.Config, m intent.Machine, t, k []byte) bool {
	if observe.CheckProfiles(c, t, k) != nil {
		return false
	}
	var talos struct {
		Contexts map[string]struct {
			Endpoints, Nodes []string
			Crt              string
		}
	}
	var kube struct {
		Current string `yaml:"current-context"`
		Users   []struct {
			Name string
			User struct {
				Crt string `yaml:"client-certificate-data"`
			}
		}
		Clusters []struct{ Cluster struct{ Server string } }
	}
	if yaml.Unmarshal(t, &talos) != nil || yaml.Unmarshal(k, &kube) != nil {
		return false
	}
	tc := talos.Contexts[c.Cluster.Name]
	if !slices.Equal(tc.Endpoints, []string{m.Address}) || len(tc.Nodes) != 0 ||
		kube.Current != "admin@"+c.Cluster.Name || kube.Users[0].Name != kube.Current ||
		kube.Clusters[0].Cluster.Server != "https://"+m.Address+":6443" {
		return false
	}
	role := func(raw, cn, org string) bool {
		der, err := base64.StdEncoding.DecodeString(raw)
		block, _ := pem.Decode(der)
		if err != nil || block == nil {
			return false
		}
		crt, err := x509.ParseCertificate(block.Bytes)
		return err == nil && crt.Subject.CommonName == cn && slices.Equal(crt.Subject.Organization, []string{org}) &&
			slices.Equal(crt.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	}
	return role(tc.Crt, "", "os:admin") && role(kube.Users[0].User.Crt, "admin", "system:masters")
}

// Child processes always reopen the same sealed bytes validated in open.
// The original directory can be removed or replaced without redirecting them.
func sealed(b []byte) (*os.File, error) {
	fd, err := unix.MemfdCreate("commission-client", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, ErrProfile
	}
	f := os.NewFile(uintptr(fd), "client")
	if _, err = f.Write(b); err == nil {
		_, err = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL)
	}
	if err != nil {
		f.Close()
		return nil, ErrProfile
	}
	return f, nil
}

func open(ctx context.Context, c intent.Config, dir, phase string) (*session, error) {
	m, h, err := target(c, phase)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	t, k, err := private(dir)
	if err != nil {
		return nil, err
	}
	defer clear(t)
	defer clear(k)
	if !profiles(c, m.Machine, t, k) {
		return nil, ErrProfile
	}
	tc, err := exec.LookPath("talosctl")
	if err != nil || !filepath.IsAbs(tc) {
		return nil, ErrTool
	}
	kc, err := exec.LookPath("kubectl-1.37")
	if err != nil || !filepath.IsAbs(kc) {
		return nil, ErrTool
	}
	out, err := run(ctx, tc, nil, "version", "--client", "--short")
	if err != nil || string(out) != "Client:\nTalos "+artifacts.Version+"\n" {
		return nil, errors.Join(ErrTool, ctx.Err())
	}
	out, err = run(ctx, kc, nil, "version", "--client", "--output=json")
	var v struct{ ClientVersion struct{ GitVersion string } }
	if err != nil || json.Unmarshal(out, &v) != nil || v.ClientVersion.GitVersion != kubernetes {
		return nil, errors.Join(ErrTool, ctx.Err())
	}
	tf, err := sealed(t)
	if err != nil {
		return nil, err
	}
	kf, err := sealed(k)
	if err != nil {
		tf.Close()
		return nil, err
	}
	const path = "/proc/self/fd/3"
	return &session{
		ctx: ctx, m: m, binding: binding{h, sha256.Sum256(t), sha256.Sum256(k)},
		close: func() { tf.Close(); kf.Close() },
		talos: func(args ...string) ([]byte, error) {
			flags := []string{"--talosconfig", path, "--context", c.Cluster.Name, "--endpoints", m.Address, "--nodes", m.Address}
			return run(ctx, tc, tf, append(flags, args...)...)
		},
		kube: func(endpoint string) ([]byte, error) {
			return run(ctx, kc, kf, "--kubeconfig", path, "--context", "admin@"+c.Cluster.Name, "--request-timeout=10s", "get", "--raw", endpoint)
		},
	}, nil
}

type bounded struct{ b bytes.Buffer }

func (w *bounded) Write(p []byte) (int, error) {
	if len(p) > 4<<20-w.b.Len() {
		return 0, ErrEvidence
	}
	return w.b.Write(p)
}

func run(ctx context.Context, bin string, profile *os.File, args ...string) ([]byte, error) {
	child, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, bin, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"LC_ALL=C", "HOME=/nonexistent", "XDG_CONFIG_HOME=/nonexistent", "KUBECONFIG=/dev/null", "TALOSCONFIG=/dev/null"}
	cmd.WaitDelay = time.Second
	if profile != nil {
		cmd.ExtraFiles = []*os.File{profile}
	}
	var out, diag bounded
	cmd.Stdout, cmd.Stderr = &out, &diag
	if cmd.Run() != nil || diag.b.Len() != 0 || child.Err() != nil {
		return nil, errors.Join(ErrPending, ctx.Err())
	}
	return out.b.Bytes(), nil
}
