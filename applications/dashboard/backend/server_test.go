package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
)

const sampleRepo = "ssh://git@git.example.invalid/platform/instance.git"
const hidden = "DO_NOT_INCLUDE_IN_RESPONSES"

func request(method, route, csrf string, body []byte) *http.Request {
	r := httptest.NewRequest(method, route, bytes.NewReader(body))
	r.Host = "127.0.0.1:8080"
	r.RemoteAddr = "127.0.0.1:9001"
	if method == "POST" {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+r.Host)
		r.Header.Set("X-Chomage-CSRF", csrf)
	}
	return r
}

func response(t *testing.T, d *dashboard, r *http.Request, status int) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)
	body := w.Body.Bytes()
	if bytes.Contains(body, []byte(hidden)) {
		t.Fatal("a protected value escaped")
	}
	if w.Code != status {
		t.Fatalf("want %d, got %d: %.200s", status, w.Code, body)
	}
	if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatal("browser policy missing")
	}
	return body
}

func stateFor(t *testing.T, d *dashboard) stateView {
	t.Helper()
	data := response(t, d, request("GET", "/api/state", "", nil), 200)
	var v stateView
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSameOriginAndCSRF(t *testing.T) {
	d := newDashboard(nil, true)
	for _, host := range []string{"localhost:9999", "127.0.0.1:8080", "[::1]:3000"} {
		r := request("GET", "/healthz", "", nil)
		r.Host = host
		response(t, d, r, 204)
	}
	for _, host := range []string{"localhost.invalid:8080", "[localhost]:8080", "localhost:00", "127.0.0.1:65536"} {
		r := request("GET", "/healthz", "", nil)
		r.Host = host
		response(t, d, r, 403)
	}
	for name, tamper := range map[string]func(*http.Request){
		"host":            func(r *http.Request) { r.Host = "attacker.invalid:8080"; r.Header.Set("Origin", "http://"+r.Host) },
		"proxy":           func(r *http.Request) { r.Header.Set("X-Forwarded-Host", "localhost") },
		"forwarded":       func(r *http.Request) { r.Header.Set("Forwarded", "host=127.0.0.1") },
		"peer":            func(r *http.Request) { r.RemoteAddr = "192.0.2.1:8080" },
		"cross-site":      func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"missing-origin":  func(r *http.Request) { r.Header.Del("Origin") },
		"origin":          func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:9999") },
		"ambiguous":       func(r *http.Request) { r.Header.Add("Origin", "http://"+r.Host) },
		"missing-token":   func(r *http.Request) { r.Header.Del("X-Chomage-CSRF") },
		"forged-token":    func(r *http.Request) { r.Header.Set("X-Chomage-CSRF", "invalid") },
		"duplicate-token": func(r *http.Request) { r.Header.Add("X-Chomage-CSRF", d.token) },
	} {
		t.Run(name, func(t *testing.T) {
			r := request("POST", "/api/commit", d.token, nil)
			tamper(r)
			response(t, d, r, 403)
		})
	}
	bad := request("GET", "/api/state", "", nil)
	bad.Header.Set("Origin", "https://unrelated.invalid")
	response(t, d, bad, 403)
	form := request("POST", "/api/validate", d.token, nil)
	form.Header.Set("Content-Type", "text/plain")
	response(t, d, form, 415)
	response(t, d, request("GET", "/api/commit", "", nil), 405)
	response(t, d, request("POST", "/api/state", d.token, nil), 405)
	for _, body := range []string{`{}`, `{"revision": "x", "revision": "y"}`, `{"path":1}`, `{"content":"bad","extra":"unknown"}`, `{}{}`, strings.Repeat(" ", (2<<20)+1)} {
		response(t, d, request("POST", "/api/commit", d.token, []byte(body)), 400)
	}
}

func sample() []resource {
	return []resource{
		distribution.NewResource("Application", "welcome", fields{"package": fields{"registry": "packages", "name": "http"}, "version": "1.0.0", "values": fields{"machine": "beacon", "message": "Example"}}),
		distribution.NewResource("Application", "widget", fields{"package": fields{"registry": "packages", "name": "dashboard"}, "namespace": "isolated", "version": "1.0.0", "values": fields{"message": hidden}}),
		distribution.NewResource("Key", "invisible", fields{"encrypted": hidden}),
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEditorTransaction(t *testing.T) {
	d := newDashboard(nil, true)
	base := strings.Repeat("a", 40)
	writes := 0
	mismatch := "namespace"
	endpoint := roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "chomage-editor.chomage-editor.svc" || req.Header.Get("Authorization") != "Bearer "+hidden {
			t.Fatal("wrong editor target or credential")
		}
		var reply any
		switch req.URL.Path {
		case "/v1/resources":
			reply = collection{base, sample()}
		case "/v1/transactions/preview", "/v1/transactions":
			var tx transaction
			if json.NewDecoder(req.Body).Decode(&tx) != nil || tx.Base != base || len(tx.Operations) != 1 {
				t.Fatal("wrong transaction")
			}
			op := tx.Operations[0]
			if op.Group != coreapi.Group || op.Kind != "Application" || op.Name != "welcome" || op.Op != "patch" || op.Patch["values"].(fields)["message"] != "Changed" {
				t.Fatal("incorrect operation")
			}
			if req.URL.Path == "/v1/transactions" {
				if tx.Approval != hidden {
					t.Fatal("missing approval")
				}
				writes++
				reply = fields{"revision": strings.Repeat("b", 40), "changed": true}
			} else {
				before := sample()[0].Spec
				after := sample()[0].Spec
				after["values"] = op.Patch["values"]
				group := op.Group
				switch mismatch {
				case "namespace":
					after["namespace"] = "foreign"
				case "group":
					group = "example.org"
				}
				reply = fields{"baseRevision": base, "approval": hidden, "changes": []fields{{"group": group, "kind": op.Kind, "name": op.Name, "before": before, "after": after}}}
			}
		default:
			t.Fatal("unexpected editor path")
		}
		body, _ := json.Marshal(reply)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	d.connect = func(context.Context) (connection, error) {
		return connection{client: &http.Client{Transport: endpoint}, token: hidden}, nil
	}
	v := stateFor(t, d)
	if len(v.Files) != 1 || v.Files[0].Path != "Application/welcome.yaml" || v.Applications[1].TemplateSpec != "" {
		t.Fatal("protected resource exposed")
	}
	submit := func(path, content string, code int) {
		data, _ := json.Marshal(map[string]string{"revision": base, "path": v.Files[0].Path, "content": content})
		response(t, d, request("POST", "/api/"+path, v.CSRF, data), code)
	}
	content := strings.Replace(v.Files[0].Content, "Example", "Changed", 1)
	submit("commit", content, 409)
	submit("validate", content, 422)
	submit("commit", content, 409)
	mismatch = "group"
	submit("validate", content, 422)
	submit("commit", content, 409)
	mismatch = ""
	submit("validate", content, 200)
	submit("commit", content+"\n", 409)
	submit("commit", content, 200)
	submit("commit", content, 409)
	if writes != 1 {
		t.Fatal("unexpected publications")
	}
}
