package commission

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"slices"
	"time"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/client"
	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

type session struct {
	ctx         context.Context
	m           enrollment
	binding     binding
	talos       func(string) ([]byte, error)
	dispatch    func() error
	voters      func() ([]*machine.EtcdMember, error)
	serviceInfo func() (*machine.ServiceInfo, error)
	files       func(string) ([]*machine.FileInfo, error)
	kube        func(string) ([]byte, error)
	close       func()
}

// Require the two single-purpose clients issued at installation. The shared
// verifier checks both trust anchors, chains, key pairs and API endpoints.
func profiles(c instance.Config, m enrollment, t, k []byte) bool {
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
	if !slices.Equal(tc.Endpoints, []string{m.nodeIP}) || len(tc.Nodes) != 0 ||
		kube.Current != "admin@"+c.Cluster.Name || kube.Users[0].Name != kube.Current ||
		kube.Clusters[0].Cluster.Server != "https://"+m.nodeIP+":6443" {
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

func open(ctx context.Context, c instance.Config, pair *observe.Profiles, phase string) (*session, error) {
	m, h, err := target(c, phase)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if pair == nil {
		return nil, ErrProfile
	}
	t, k := pair.Talos, pair.Kubernetes
	if !profiles(c, m, t, k) {
		return nil, ErrProfile
	}
	node := m.nodeIP
	api, err := observe.NewKubernetes(k)
	if err != nil {
		return nil, ErrProfile
	}
	tclient, err := clients.NewTalos(ctx, t, c.Cluster.Name, node)
	if err != nil {
		return nil, ErrProfile
	}
	return &session{
		ctx: ctx, m: m, binding: binding{h, sha256.Sum256(t), sha256.Sum256(k)},
		close: func() { tclient.Close(); api.Close() },
		talos: func(kind string) ([]byte, error) {
			var b []byte
			var e error
			switch kind {
			case "version":
				b, e = tclient.Server(ctx, node)
			case "firmware":
				b, e = tclient.Firmware(ctx, node)
			default:
				b, e = tclient.Resources(ctx, node, namespace(kind), kind)
			}
			if e != nil {
				return nil, errors.Join(ErrPending, ctx.Err())
			}
			return b, nil
		},
		voters: func() ([]*machine.EtcdMember, error) {
			v, e := tclient.Members(ctx, node)
			if e != nil {
				return nil, ErrPending
			}
			return v, nil
		},
		files: func(root string) ([]*machine.FileInfo, error) { return tclient.Files(ctx, node, root) },
		serviceInfo: func() (*machine.ServiceInfo, error) {
			wait, cancel := context.WithTimeout(client.WithNode(ctx, node), 15*time.Second)
			defer cancel()
			services, e := tclient.ServiceInfo(wait, "etcd")
			if e != nil {
				return nil, ErrPending
			}
			if len(services) != 1 || !clients.ValidNode(services[0].Metadata, node) {
				return nil, ErrUnsafe
			}
			return services[0].Service, nil
		},
		dispatch: func() error {
			wait, cancel := context.WithTimeout(client.WithNode(ctx, node), 15*time.Second)
			defer cancel()
			return tclient.Bootstrap(wait, &machine.BootstrapRequest{})
		},
		kube: func(endpoint string) ([]byte, error) {
			b, e := api.Request(ctx, "GET", endpoint, nil, 4<<20)
			if e != nil {
				return nil, errors.Join(ErrPending, ctx.Err())
			}
			return b, nil
		},
	}, nil
}
