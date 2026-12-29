package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"slices"

	"github.com/go-git/go-git/v6/plumbing/transport"
	gitssh "github.com/go-git/go-git/v6/plumbing/transport/ssh"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// The mounted key contains the whole SSH mapping, including trusted host keys.
// Match explicit OpenSSH host entries in memory, without consulting ~/.ssh.
type writer struct {
	signer ssh.Signer
	hosts  []byte
}

func writerAuth(data []byte) (writer, error) {
	var fields map[string]string
	if yaml.UnmarshalStrict(data, &fields) != nil || fields["known_hosts"] == "" {
		return writer{}, errors.New("expected SSH identity and known_hosts")
	}
	key, err := gitssh.NewPublicKeys("", []byte(fields["identity"]), fields["password"])
	if err != nil {
		return writer{}, err
	}
	return writer{key.Signer, []byte(fields["known_hosts"])}, nil
}

func (w writer) ClientConfig(_ context.Context, req *transport.Request) (*ssh.ClientConfig, error) {
	u := req.URL
	host := knownhosts.Normalize(net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "22")))
	cfg := &ssh.ClientConfig{User: cmp.Or(u.User.Username(), "git"), Auth: []ssh.AuthMethod{ssh.PublicKeys(w.signer)}}
	trusted := map[string]bool{}
	for data := w.hosts; len(data) > 0; {
		marker, names, key, _, rest, err := ssh.ParseKnownHosts(data)
		if err == io.EOF {
			break
		}
		if err != nil || marker != "" {
			return nil, errors.New("expected plain known_hosts entries")
		}
		data = rest
		if !slices.Contains(names, host) {
			continue
		}
		trusted[string(key.Marshal())] = true
		if key.Type() == ssh.KeyAlgoRSA {
			cfg.HostKeyAlgorithms = append(cfg.HostKeyAlgorithms, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		} else {
			cfg.HostKeyAlgorithms = append(cfg.HostKeyAlgorithms, key.Type())
		}
	}
	if len(trusted) == 0 {
		return nil, errors.New("missing trusted host key")
	}
	cfg.HostKeyCallback = func(address string, _ net.Addr, key ssh.PublicKey) error {
		if knownhosts.Normalize(address) != host || !trusted[string(key.Marshal())] {
			return errors.New("untrusted SSH host")
		}
		return nil
	}
	return cfg, nil
}
