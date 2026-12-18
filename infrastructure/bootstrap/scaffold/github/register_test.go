package github

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

const repo = "https://api.github.com/repos/Example/instance"
const sentinel = "synthetic-do-not-echo"

// Only synthetic public bytes are used. No keys are generated or read.
func public(seed byte) string {
	key, err := ssh.NewPublicKey(ed25519.PublicKey(bytes.Repeat([]byte{seed}, ed25519.PublicKeySize)))
	if err != nil {
		panic(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func request() Request {
	return Request{
		Repository:      "ssh://git@github.com/Example/instance.git",
		FluxPublic:      []byte(public(1) + " " + sentinel + "\n"),
		DashboardWriter: true, DashboardPublic: []byte(public(2) + "\n"),
	}
}

func existing(id int64, title, key string, readonly bool) deployKey {
	return deployKey{
		ID: id, URL: repo + "/keys/" + strconv.FormatInt(id, 10), Title: title,
		Key: key, ReadOnly: &readonly, Enabled: true, Verified: true,
	}
}

func reply(code int, data any) *http.Response {
	b, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(b))}
}

type fakeAPI struct {
	t         *testing.T
	info      map[string]any
	keys      []deployKey
	writes    []createKey
	calls     []string
	intercept func(call string) (*http.Response, error)
}

func fixture(t *testing.T) *fakeAPI {
	return &fakeAPI{t: t, keys: []deployKey{}, info: map[string]any{
		"id": 101, "url": repo, "full_name": "Example/instance", "name": "instance",
		"owner":   map[string]any{"login": "Example", "id": 7},
		"private": true, "visibility": "private", "fork": false, "archived": false, "disabled": false,
		"permissions": map[string]any{"admin": true},
	}}
}

func (f *fakeAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	f.t.Helper()
	if req.Header.Get("Authorization") != "Bearer "+sentinel || req.Header.Get("X-GitHub-Api-Version") == "" ||
		req.Host != "api.github.com" || req.URL.Scheme != "https" || req.URL.User != nil {
		f.t.Fatal("unsafe request identity")
	}
	call := req.Method + " " + req.URL.String()
	f.calls = append(f.calls, call)
	if f.intercept != nil {
		if resp, err := f.intercept(call); resp != nil || err != nil {
			return resp, err
		}
	}
	switch call {
	case "GET " + repo:
		return reply(200, f.info), nil
	case "GET " + repo + "/keys":
		return reply(200, f.keys), nil
	case "POST " + repo + "/keys":
		if len(f.calls) < 4 || f.calls[len(f.calls)-2] != "GET "+repo || f.calls[len(f.calls)-3] != "GET "+repo+"/keys" {
			f.t.Fatal("missing immediate preflight")
		}
		defer req.Body.Close()
		b, err := io.ReadAll(req.Body)
		var fields map[string]any
		if err != nil || json.Unmarshal(b, &fields) != nil || len(fields) != 3 || bytes.Contains(b, []byte(sentinel)) || req.Header.Get("Content-Type") != "application/json" {
			f.t.Fatal("unexpected POST body or leaked key comment")
		}
		key, keyOK := fields["key"].(string)
		title, titleOK := fields["title"].(string)
		readonly, modeOK := fields["read_only"].(bool)
		if !keyOK || !titleOK || !modeOK {
			f.t.Fatal("registration must explicitly request title, key and role")
		}
		f.writes = append(f.writes, createKey{Title: title, Key: key, ReadOnly: readonly})
		k := existing(int64(11+len(f.writes)), title, key, readonly)
		f.keys = append(f.keys, k)
		return reply(201, k), nil
	default:
		f.t.Fatal("unexpected endpoint or method")
		return nil, errors.New("unreachable")
	}
}

func run(t *testing.T, r Request, rt http.RoundTripper) (Result, error) {
	t.Helper()
	res, err := register(t.Context(), r, []byte(sentinel), rt)
	if err != nil && (strings.Contains(err.Error(), sentinel) || strings.Contains(err.Error(), public(1))) {
		t.Fatal("returned sensitive data in a diagnostic")
	}
	return res, err
}

func TestRegisterAndRepeat(t *testing.T) {
	f := fixture(t)
	f.keys = append(f.keys, existing(9, "unrelated", public(3), false))
	res, err := run(t, request(), f)
	if err != nil || res != (Result{Created, Created}) {
		t.Fatal(res, err)
	}
	expected := []createKey{
		{Title: "chomage-flux", Key: public(1), ReadOnly: true},
		{Title: "chomage-dashboard-writer", Key: public(2), ReadOnly: false},
	}
	if !reflect.DeepEqual(f.writes, expected) {
		t.Fatal("incorrect grant or unexpected key material")
	}
	res, err = run(t, request(), f)
	if err != nil || res != (Result{Present, Present}) || len(f.writes) != 2 {
		t.Fatal("not idempotent", res, err)
	}
}

func TestOnlyFlux(t *testing.T) {
	f := fixture(t)
	req := Request{Repository: "https://github.com/Example/instance.git", FluxPublic: []byte(public(1))}
	res, err := run(t, req, f)
	if err != nil || res != (Result{Created, NotRequested}) || len(f.writes) != 1 || !f.writes[0].ReadOnly {
		t.Fatal(res, err)
	}
}

func TestRejectInvalidInputsWithoutNetwork(t *testing.T) {
	f := fixture(t)
	for _, raw := range []string{
		"", "https://github.com/Example/instance", "https://github.com/Example/instance.git?token=" + sentinel,
		"https://github.com.invalid/Example/instance.git", "https://" + sentinel + "@github.com/Example/instance.git",
		"https://github.com/Example/../instance.git", "https://github.com/Example/a%2Fb.git",
		"ssh://git@github.com:22/Example/instance.git", "ssh://other@github.com/Example/instance.git",
		"git@github.com:Example/instance.git", "https://github.com/Example/instance.git.git",
	} {
		req := request()
		req.Repository = raw
		if _, err := run(t, req, f); err == nil {
			t.Fatal("accepted unsafe repository")
		}
	}
	for _, modify := range []func(*Request){
		func(r *Request) { r.FluxPublic = nil },
		func(r *Request) { r.FluxPublic = []byte("not-a-key " + sentinel) },
		func(r *Request) { r.FluxPublic = []byte("restrict " + public(1)) },
		func(r *Request) { r.FluxPublic = []byte(public(1) + "\n" + public(2)) },
		func(r *Request) { r.DashboardWriter = false },
		func(r *Request) { r.DashboardPublic = nil },
		func(r *Request) { r.DashboardPublic = []byte(public(1) + " another-comment") },
	} {
		req := request()
		modify(&req)
		if _, err := run(t, req, f); err == nil {
			t.Fatal("accepted ambiguous or unapproved key")
		}
	}
	for _, bad := range []string{"", "\n", "token\nInjected: x", strings.Repeat("x", 8193)} {
		if _, err := register(t.Context(), request(), []byte(bad), f); err == nil {
			t.Fatal("accepted invalid authentication header")
		}
	}
	if len(f.calls) != 0 {
		t.Fatal("invalid input reached the transport")
	}
}

func TestRequirePrivateRepositoryAndAdmin(t *testing.T) {
	for field, value := range map[string]any{
		"id": nil, "full_name": "example/instance", "name": "other", "url": repo + "/redirect",
		"owner": map[string]any{"id": 7, "login": "Other"}, "private": false, "visibility": "internal",
		"archived": true, "fork": true, "disabled": nil, "permissions": map[string]any{"admin": false},
	} {
		t.Run(field, func(t *testing.T) {
			f := fixture(t)
			f.info[field] = value
			if _, err := run(t, request(), f); err == nil || len(f.calls) != 1 || len(f.writes) != 0 {
				t.Fatal("unsafe repository passed validation")
			}
		})
	}
	for _, field := range []string{"id", "owner", "permissions"} {
		t.Run("changed-"+field, func(t *testing.T) {
			f := fixture(t)
			f.intercept = func(call string) (*http.Response, error) {
				if call == "GET "+repo+"/keys" {
					switch field {
					case "id":
						f.info[field] = 999
					case "owner":
						f.info[field] = map[string]any{"login": "Example", "id": 999}
					case "permissions":
						f.info[field] = nil
					}
				}
				return nil, nil
			}
			if _, err := run(t, request(), f); err == nil || len(f.writes) != 0 {
				t.Fatal("missed repository transfer or revoked admin")
			}
		})
	}
}

func TestPreflightBothRolesBeforeFirstWrite(t *testing.T) {
	writer := existing(2, "chomage-dashboard-writer", public(2), false)
	for name, modify := range map[string]func(*deployKey){
		"title-conflict": func(k *deployKey) { k.Key = public(4) },
		"other-title":    func(k *deployKey) { k.Title = "another" },
		"wrong-role":     func(k *deployKey) { v := true; k.ReadOnly = &v },
		"unknown-role":   func(k *deployKey) { k.ReadOnly = nil },
		"unverified":     func(k *deployKey) { k.Verified = false },
		"disabled":       func(k *deployKey) { k.Enabled = false },
		"other-repo":     func(k *deployKey) { k.URL = "https://api.github.com/repos/Other/instance/keys/2" },
		"flux-write":     func(k *deployKey) { *k = existing(2, "chomage-flux", public(1), false) },
		"duplicate-id":   func(k *deployKey) { k.ID = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			k := writer
			modify(&k)
			f.keys = []deployKey{existing(1, "other", public(3), true), k}
			if _, err := run(t, request(), f); err == nil || len(f.writes) != 0 {
				t.Fatal("first write occurred before full validation")
			}
		})
	}
}

type runnerFunc func(*http.Request) (*http.Response, error)

func (fn runnerFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestPartialProgressAndSafeRetry(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(strconv.FormatBool(accepted), func(t *testing.T) {
			f := fixture(t)
			interrupted := runnerFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == "POST" && len(f.writes) == 1 {
					if accepted {
						resp, _ := f.RoundTrip(r)
						resp.Body.Close()
					} else {
						r.Body.Close()
					}
					return nil, errors.New(sentinel)
				}
				return f.RoundTrip(r)
			})
			res, err := run(t, request(), interrupted)
			if err == nil || res != (Result{Created, Unconfirmed}) {
				t.Fatal("ambiguous response lost partial progress", res, err)
			}
			res, err = run(t, request(), f)
			want := Created
			if accepted {
				want = Present
			}
			if err != nil || res != (Result{Present, want}) || len(f.writes) != 2 {
				t.Fatal("retry duplicated or dropped a role", res, err)
			}
		})
	}
}

func TestReadbackRequired(t *testing.T) {
	for _, action := range []string{"wrong-id", "wrong-mode", "missing", "revoked-admin"} {
		t.Run(action, func(t *testing.T) {
			f := fixture(t)
			f.intercept = func(call string) (*http.Response, error) {
				if len(f.writes) == 1 && call == "GET "+repo+"/keys" {
					switch action {
					case "wrong-id":
						f.keys[0] = existing(777, "chomage-flux", public(1), true)
					case "wrong-mode":
						f.keys[0] = existing(12, "chomage-flux", public(1), false)
					case "missing":
						f.keys = []deployKey{}
					case "revoked-admin":
						f.info["permissions"] = nil
					}
				}
				return nil, nil
			}
			res, err := run(t, request(), f)
			if err == nil || res != (Result{Unconfirmed, Pending}) || len(f.writes) != 1 {
				t.Fatal("continued after failed readback", res, err)
			}
		})
	}
}

func TestRejectRedirectOrIncompleteResponses(t *testing.T) {
	for _, action := range []string{"redirect", "pagination", "null", "failure", "oversize", "malformed"} {
		t.Run(action, func(t *testing.T) {
			f := fixture(t)
			f.intercept = func(call string) (*http.Response, error) {
				if call != "GET "+repo+"/keys" {
					return nil, nil
				}
				resp := reply(200, []deployKey{})
				switch action {
				case "redirect":
					resp.StatusCode = 307
					resp.Header.Set("Location", repo+"/other")
				case "pagination":
					resp.Header.Set("Link", "<https://other.invalid/>; rel=next")
				case "null":
					return reply(200, nil), nil
				case "failure":
					return reply(403, sentinel), nil
				case "oversize":
					return reply(200, strings.Repeat("x", (2<<20)+1)), nil
				case "malformed":
					resp.Body = io.NopCloser(strings.NewReader(sentinel))
				}
				return resp, nil
			}
			if _, err := run(t, request(), f); err == nil || len(f.calls) != 2 || len(f.writes) != 0 {
				t.Fatal("followed a redirect or acted on ambiguous state")
			}
		})
	}
}

func TestCanceledBeforeFirstRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := fixture(t)
	if _, err := register(ctx, request(), []byte(sentinel), f); err == nil || len(f.calls) != 0 {
		t.Fatal("ignored cancellation")
	}
}

func TestNoPostRedirectOrReplay(t *testing.T) {
	f := fixture(t)
	f.keys = []deployKey{existing(7, "chomage-dashboard-writer", public(2), false)}
	posts := 0
	runner := runnerFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost {
			return f.RoundTrip(r)
		}
		posts++
		r.Body.Close()
		resp := reply(http.StatusTemporaryRedirect, sentinel)
		resp.Header.Set("Location", "https://api.github.com/repos/Other/instance/keys")
		return resp, nil
	})
	res, err := run(t, request(), runner)
	if err == nil || posts != 1 || res != (Result{Unconfirmed, Present}) {
		t.Fatal("followed a redirect, retried a POST, or lost existing writer state", res, err)
	}
}

func TestWrongCreatedRoleStopsBeforeWriter(t *testing.T) {
	f := fixture(t)
	runner := runnerFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := f.RoundTrip(r)
		if r.Method == http.MethodPost {
			resp.Body.Close()
			return reply(http.StatusCreated, existing(12, "chomage-flux", public(1), false)), nil
		}
		return resp, err
	})
	res, err := run(t, request(), runner)
	if err == nil || res != (Result{Unconfirmed, Pending}) || len(f.writes) != 1 {
		t.Fatal("continued after the API returned an unexpected role", res, err)
	}
}
