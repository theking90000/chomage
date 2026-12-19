package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
)

var errBinding = errors.New("The Flux binding or Git access is unavailable or changed. Verify access and refresh.")

type platform struct {
	dir    string
	client func() (kubeReader, error)
}

// Stable across status updates. A replacement object, changed spec or rotated
// credential invalidates a previous review even if the Git SHA is identical.
type grant struct {
	Reference, URL, Target           string
	SyncUID, SourceUID               string
	SyncGeneration, SourceGeneration int64
	Reader, Writer                   string
	HostKeys                         [32]byte
}

type access struct {
	grant  grant
	live   gitOpsView
	client kubeReader
	git    repository
	writer credential
	token  string
}

func (a *access) close() {
	clear(a.git.reader.key)
	clear(a.writer.key)
}

func splitRef(ref string) (namespace, name string, ok bool) {
	namespace, name, ok = strings.Cut(ref, "/")
	return namespace, name, ok && intent.Name(namespace) && intent.Name(name)
}

func (d *dashboard) resolve(ctx context.Context) (access, error) {
	if d.opt.git.local != "" {
		return access{git: d.opt.git, token: d.token}, nil
	}
	p := d.opt.platform
	ref, err := smallFile(filepath.Join(p.dir, "binding"), "kustomization", 127, false)
	if err != nil || p.client == nil {
		return access{}, errBinding
	}
	k, err := p.client()
	if err != nil {
		return access{}, errBinding
	}
	binding, g, err := k.binding(ctx, string(ref))
	if err != nil {
		return access{}, errBinding
	}
	reader, err := projected(filepath.Join(p.dir, "reader"), binding.URL)
	if err != nil {
		return access{}, errBinding
	}
	binding.Reader = reader.public
	binding.HostKeys = sha256.Sum256(reader.hosts)
	a := access{grant: binding, live: g, client: k, git: repository{url: binding.URL, reader: reader}}
	writer, err := projected(filepath.Join(p.dir, "writer"), binding.URL)
	if err != nil || writer.public == reader.public || !bytes.Equal(reader.hosts, writer.hosts) {
		clear(writer.key)
		return a, nil
	}
	a.writer = writer
	a.grant.Writer = writer.public
	mac := hmac.New(sha256.New, []byte(d.token))
	_ = json.NewEncoder(mac).Encode(a.grant)
	a.token = hex.EncodeToString(mac.Sum(nil))
	return a, nil
}

func (a *access) recheck(ctx context.Context, d *dashboard) error {
	if a.git.local != "" {
		return nil
	}
	fresh, err := d.resolve(ctx)
	defer fresh.close()
	if err != nil || fresh.grant != a.grant {
		return errBinding
	}
	a.live = fresh.live
	a.client = fresh.client
	return nil
}
