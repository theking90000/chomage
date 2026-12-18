// Package github registers repository-scoped deploy keys only after explicit
// operator consent. A CLI can call Register after initialization or on a retry
// using the same public key files. Request the dashboard writer separately.
// Supply an authenticated github.com token in memory and clear it after use.
// Report both result states even when registration returns an error.
package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// Request uses the canonical GitHub SSH or HTTPS clone URL ending in .git.
// Public keys must be single OpenSSH Ed25519 public lines. Their comments
// are stripped before comparison and publication.
type Request struct {
	Repository      string
	FluxPublic      []byte
	DashboardWriter bool
	DashboardPublic []byte
}

// State describes the last verified outcome for a role in this invocation.
type State string

const (
	NotRequested State = "not requested"
	Pending      State = "pending"
	Present      State = "already present"
	Created      State = "created and verified"
	Unconfirmed  State = "creation unconfirmed"
)

// Result describes independent role outcomes. A later failure leaves earlier
// grants in place so the same request can be retried without key rotation.
type Result struct {
	Flux      State
	Dashboard State
}

type createKey struct {
	Title    string `json:"title"`
	Key      string `json:"key"`
	ReadOnly bool   `json:"read_only"`
}

type role struct {
	want  createKey
	state *State
	id    int64
}

var cloneURL = regexp.MustCompile(`^(ssh://git@|https://)github\.com/([A-Za-z0-9][A-Za-z0-9-]{0,38})/([A-Za-z0-9._-]{1,100})\.git$`)

func repository(raw string) (string, error) {
	m := cloneURL.FindStringSubmatch(raw)
	if m == nil || strings.HasSuffix(m[2], "-") || strings.Contains(m[2], "--") ||
		strings.HasSuffix(m[3], ".") || strings.Contains(m[3], "..") || strings.HasSuffix(strings.ToLower(m[3]), ".git") {
		return "", errors.New("expected a canonical github.com owner/repository clone URL ending in .git")
	}
	return m[2] + "/" + m[3], nil
}

func publicLine(raw []byte, ed25519Only bool) (string, error) {
	invalid := errors.New("expected a single valid OpenSSH public key")
	if len(raw) == 0 || len(raw) > 16384 {
		return "", invalid
	}
	line := bytes.TrimSuffix(raw, []byte("\n"))
	if bytes.ContainsAny(line, "\r\n\x00") || !bytes.Equal(bytes.TrimSpace(line), line) {
		return "", invalid
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey(line)
	if err != nil || len(options) != 0 || len(rest) != 0 || ed25519Only && key.Type() != ssh.KeyAlgoED25519 {
		return "", invalid
	}
	canonical := bytes.TrimSuffix(ssh.MarshalAuthorizedKey(key), []byte("\n"))
	if !bytes.HasPrefix(line, canonical) || len(line) > len(canonical) && line[len(canonical)] != ' ' {
		return "", invalid
	}
	return string(canonical), nil
}

func plan(req Request, result *Result) ([]role, error) {
	flux, err := publicLine(req.FluxPublic, true)
	if err != nil {
		return nil, errors.New("supply the Flux Ed25519 public key")
	}
	roles := []role{{want: createKey{Title: "chomage-flux", Key: flux, ReadOnly: true}, state: &result.Flux}}
	if !req.DashboardWriter {
		if len(req.DashboardPublic) != 0 {
			return nil, errors.New("dashboard public key supplied without explicit writer selection")
		}
		return roles, nil
	}
	writer, err := publicLine(req.DashboardPublic, true)
	if err != nil || writer == flux {
		return nil, errors.New("supply a distinct dashboard writer Ed25519 public key")
	}
	return append(roles, role{
		want:  createKey{Title: "chomage-dashboard-writer", Key: writer, ReadOnly: false},
		state: &result.Dashboard,
	}), nil
}

// Register reconciles only the requested keys. It never edits or deletes a
// key and never retries a POST. On Unconfirmed, inspect the repository and
// retry with the same keys. A fresh read will recognize a completed write.
func Register(ctx context.Context, req Request, token []byte) (Result, error) {
	transport := newTransport()
	defer transport.CloseIdleConnections()
	return register(ctx, req, token, transport)
}

func register(ctx context.Context, req Request, token []byte, runner http.RoundTripper) (Result, error) {
	result := Result{Flux: Pending, Dashboard: NotRequested}
	if req.DashboardWriter {
		result.Dashboard = Pending
	}
	name, err := repository(req.Repository)
	if err != nil {
		return result, err
	}
	roles, err := plan(req, &result)
	if err != nil {
		return result, err
	}
	if !validToken(token) {
		return result, errors.New("a GitHub authentication token is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	a := api{repo: name, token: token, runner: runner}
	if err = a.checkRepository(ctx); err != nil {
		return result, err
	}
	// Check every requested role before granting either one. Each scan ends
	// with a fresh repository-identity and admin check before the next write.
	if err = a.scan(ctx, roles); err != nil {
		return result, err
	}
	for i := range roles {
		r := &roles[i]
		if r.id != 0 {
			continue
		}
		if err = ctx.Err(); err != nil {
			return result, err
		}
		*r.state = Unconfirmed
		var added deployKey
		err = a.call(ctx, "/keys", &r.want, &added)
		if err != nil || !a.matches(added, r.want) {
			return result, fmt.Errorf("%s registration unconfirmed, check deploy keys and rerun with the same public keys", r.want.Title)
		}
		r.id = added.ID
		if err = a.scan(ctx, roles); err != nil {
			return result, fmt.Errorf("%s readback failed, %w", r.want.Title, err)
		}
		*r.state = Created
	}
	return result, nil
}

type deployKey struct {
	ID       int64  `json:"id"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	Key      string `json:"key"`
	ReadOnly *bool  `json:"read_only"`
	Enabled  bool   `json:"enabled"`
	Verified bool   `json:"verified"`
}

func (a api) owns(k deployKey) bool {
	return k.ID > 0 && k.URL == a.endpoint()+"/keys/"+strconv.FormatInt(k.ID, 10)
}

func (a api) matches(k deployKey, want createKey) bool {
	key, err := publicLine([]byte(k.Key), true)
	return err == nil && a.owns(k) && key == want.Key && k.Title == want.Title && k.Enabled && k.Verified &&
		k.ReadOnly != nil && *k.ReadOnly == want.ReadOnly
}

func (a *api) scan(ctx context.Context, roles []role) error {
	var keys []deployKey
	if err := a.call(ctx, "/keys", nil, &keys); err != nil || keys == nil {
		return errors.New("cannot establish the complete deploy-key list, check repository administration access")
	}
	seen := map[int64]bool{}
	found := make([]int64, len(roles))
	for _, k := range keys {
		line, err := publicLine([]byte(k.Key), false)
		if err != nil || !a.owns(k) || seen[k.ID] || k.Title == "" {
			return errors.New("invalid or ambiguous deploy-key list")
		}
		seen[k.ID] = true
		for i, r := range roles {
			if line != r.want.Key && !strings.EqualFold(strings.TrimSpace(k.Title), r.want.Title) {
				continue
			}
			if !a.matches(k, r.want) || found[i] != 0 {
				return fmt.Errorf("%s conflicts with an existing title, key or permission, review deploy keys before retrying", r.want.Title)
			}
			found[i] = k.ID
		}
	}
	for i := range roles {
		if roles[i].id != 0 && roles[i].id != found[i] {
			return errors.New("a verified deploy key changed or disappeared, review repository access")
		}
	}
	if err := a.checkRepository(ctx); err != nil {
		return err
	}
	for i := range roles {
		roles[i].id = found[i]
		if found[i] != 0 && *roles[i].state == Pending {
			*roles[i].state = Present
		}
	}
	return nil
}
