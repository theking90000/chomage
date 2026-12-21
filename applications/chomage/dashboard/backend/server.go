package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

type dashboard struct {
	opt       options
	web       *os.Root
	token     string
	operation chan struct{}
}

func newDashboard(opt options, web *os.Root) *dashboard {
	d := &dashboard{opt: opt, web: web, operation: make(chan struct{}, 1)}
	if opt.git.local == "" || opt.edit {
		d.token = rand.Text()
	}
	return d
}

var webPath = regexp.MustCompile("^assets/[A-Za-z0-9_-]+[.](js|css)$")

func (d *dashboard) asset(name string) ([]byte, error) {
	if name != "index.html" && !webPath.MatchString(name) {
		return nil, errSetup
	}
	info, err := d.web.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return nil, errSetup
	}
	file, err := d.web.Open(name)
	if err != nil {
		return nil, errSetup
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errSetup
	}
	return io.ReadAll(io.LimitReader(file, 2<<20))
}

func localRequest(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() || r.URL.IsAbs() {
		return false
	}
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		if r.Host != "localhost" && r.Host != "127.0.0.1" && r.Host != "[::1]" {
			return false
		}
	} else {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 || strconv.FormatUint(n, 10) != port || net.JoinHostPort(host, port) != r.Host ||
			host != "127.0.0.1" && host != "localhost" && host != "::1" {
			return false
		}
	}
	for key := range r.Header {
		switch strings.ToLower(key) {
		case "forwarded", "via", "x-real-ip", "x-original-url", "x-rewrite-url":
			return false
		}
		if strings.HasPrefix(strings.ToLower(key), "x-forwarded-") {
			return false
		}
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" && !(sites[0] == "none" && r.Method == "GET") {
		return false
	}
	origins := r.Header.Values("Origin")
	return (len(origins) == 0 && r.Method == "GET") || (len(origins) == 1 && origins[0] == "http://"+r.Host)
}

func answer(w http.ResponseWriter, status int, data any) {
	bytes, err := json.Marshal(data)
	if err != nil || len(bytes) > 8<<20 {
		status = http.StatusRequestEntityTooLarge
		bytes = []byte(`{"valid":false,"error":"Response exceeds dashboard limits."}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(bytes)
}

func failure(w http.ResponseWriter, status int, message string) {
	answer(w, status, map[string]any{"valid": false, "error": message})
}

func (d *dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	if !localRequest(r) {
		failure(w, 403, "Loopback, same-origin access required.")
		return
	}
	if r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" {
		failure(w, 404, "Not found.")
		return
	}
	switch r.URL.Path {
	case "/api/state", "/api/validate", "/api/commit":
		d.api(w, r)
	default:
		if r.Method != "GET" {
			failure(w, 405, "GET required.")
			return
		}
		if r.URL.Path == "/healthz" {
			w.WriteHeader(204)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		data, err := d.asset(name)
		if err != nil {
			failure(w, 404, "Not found.")
			return
		}
		kind := "text/html"
		if strings.HasSuffix(name, ".css") {
			kind = "text/css"
		} else if strings.HasSuffix(name, ".js") {
			kind = "text/javascript"
		}
		h.Set("Content-Type", kind+"; charset=utf-8")
		_, _ = w.Write(data)
	}
}

// Reject duplicate, unknown and case-folded keys. The editor sends only four
// strings, with an empty message at validation time.
func decodeEdit(reader io.Reader) (editRequest, bool) {
	var edit editRequest
	decoder := json.NewDecoder(reader)
	fields := map[string]*string{"revision": &edit.Revision, "content": &edit.Content, "path": &edit.Path, "message": &edit.Message}
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return edit, false
	}
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil {
			return edit, false
		}
		val, err := decoder.Token()
		text, ok := val.(string)
		if err != nil || !ok {
			return edit, false
		}
		*fields[name] = text
		delete(fields, name)
	}
	end, err := decoder.Token()
	return edit, len(fields) == 0 && err == nil && end == json.Delim('}') && decoder.Decode(new(any)) == io.EOF
}

func (d *dashboard) api(w http.ResponseWriter, r *http.Request) {
	reading := r.URL.Path == "/api/state"
	commit := r.URL.Path == "/api/commit"
	if reading && r.Method != "GET" || !reading && r.Method != "POST" {
		failure(w, 405, "Method not allowed.")
		return
	}
	var edit editRequest
	if !reading {
		tokens := r.Header.Values("X-Chomage-CSRF")
		if len(tokens) != 1 || tokens[0] == "" || d.opt.git.local != "" && subtle.ConstantTimeCompare([]byte(tokens[0]), []byte(d.token)) != 1 {
			failure(w, 403, "Editing requires authorization.")
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
			failure(w, 415, "Expected a JSON document.")
			return
		}
		var ok bool
		edit, ok = decodeEdit(http.MaxBytesReader(w, r.Body, 2<<20))
		if !ok || !edit.valid(commit) {
			failure(w, 400, "Invalid edit. Check the file, revision, content and commit message.")
			return
		}
		edit.Message = strings.TrimSpace(edit.Message)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	// One disposable shallow repository at a time bounds scratch use. Each
	// submission re-fetches main and validates the complete snapshot again.
	select {
	case d.operation <- struct{}{}:
		defer func() { <-d.operation }()
	case <-ctx.Done():
		failure(w, 503, "The dashboard is busy. Retry shortly.")
		return
	}
	var state stateView
	var revision string
	var validation error
	a, err := d.resolve(ctx)
	if err != nil {
		failure(w, 503, errBinding.Error())
		return
	}
	defer a.close()
	if !reading && (a.token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Chomage-CSRF")), []byte(a.token)) != 1) {
		failure(w, 403, "Editing requires current authorization. Refresh and review the change again.")
		return
	}
	err = a.git.withSession(ctx, func(s *gitSession) error {
		if !reading && edit.Revision != s.head {
			return errConflict
		}
		files, err := s.documents(ctx)
		if err != nil {
			return err
		}
		snapshot, err := readSnapshot(files)
		if err != nil {
			return err
		}
		if reading {
			state = snapshot.view(s.head, a.token, a.git.local == "")
			if a.git.local == "" {
				a.client.applications(ctx, state.Applications, a.grant, snapshot.config.Applications)
				if err := a.recheck(ctx, d); err != nil {
					return err
				}
				state.GitOps = a.live
				if state.GitOps.Applied != state.Revision && state.GitOps.Ready != nil && *state.GitOps.Ready {
					state.GitOps.Ready = nil
				}
			}
			return nil
		}
		validation = snapshot.validate(edit, commit)
		if validation == nil && commit {
			s.recheck = func(ctx context.Context) error { return a.recheck(ctx, d) }
			s.writer = a.writer
			revision, err = s.publish(ctx, edit)
		} else {
			err = a.recheck(ctx, d)
		}
		return err
	})
	switch {
	case errors.Is(err, errBinding):
		failure(w, 503, errBinding.Error())
	case errors.Is(err, errConflict):
		failure(w, 409, errConflict.Error())
	case errors.Is(err, errPush):
		failure(w, 502, errPush.Error())
	case errors.Is(err, errDocument), errors.Is(err, errSize):
		failure(w, 422, err.Error())
	case err != nil:
		failure(w, 502, errGit.Error())
	case validation != nil:
		failure(w, 422, validation.Error())
	case reading:
		answer(w, 200, state)
	default:
		answer(w, 200, map[string]any{"valid": true, "revision": revision, "blockers": []any{}, "changes": []any{}})
	}
}

type fileView struct {
	Path      string     `json:"path"`
	Content   string     `json:"content"`
	Documents []document `json:"documents"`
}
type machineView struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Address  string `json:"address"`
	Arch     string `json:"arch"`
	Firmware string `json:"firmware"`
	Source   string `json:"source,omitempty"`
	Hostname string `json:"hostname"`
}
type applicationView struct {
	Name         string `json:"name"`
	Package      string `json:"package"`
	Version      string `json:"version"`
	Machine      string `json:"machine,omitempty"`
	Source       string `json:"source,omitempty"`
	TemplateSpec string `json:"templateSpec,omitempty"`
	State        string `json:"state,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Message      string `json:"message,omitempty"`
	ObservedAt   string `json:"observedAt,omitempty"`
}
type gitOpsView struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Sync       string `json:"syncNamespace"`
	Workload   string `json:"workloadNamespace"`
	Desired    string `json:"desiredRevision,omitempty"`
	Applied    string `json:"appliedRevision,omitempty"`
	Ready      *bool  `json:"ready,omitempty"`
	ObservedAt string `json:"observedAt,omitempty"`
}
type stateView struct {
	Instance     string            `json:"instance"`
	Revision     string            `json:"revision"`
	CSRF         string            `json:"csrf"`
	CanEdit      bool              `json:"canEdit"`
	Push         bool              `json:"push"`
	Files        []fileView        `json:"files"`
	Machines     []machineView     `json:"machines"`
	Applications []applicationView `json:"applications"`
	Cluster      map[string]string `json:"cluster"`
	GitOps       gitOpsView        `json:"gitops"`
	ObservedAt   string            `json:"observedAt"`
	Blockers     []any             `json:"blockers"`
	Changes      []any             `json:"changes"`
}

func (s snapshot) view(revision, token string, push bool) stateView {
	c := s.config
	cl := c.Cluster
	v := stateView{Instance: cl.Name, Revision: revision, CSRF: token, CanEdit: token != "", Push: push && token != "",
		Files: []fileView{}, Machines: []machineView{}, Applications: []applicationView{}, Blockers: []any{}, Changes: []any{},
		Cluster: map[string]string{"talos": cl.Talos, "kubernetes": cl.Kubernetes, "flux": cl.Flux, "source": s.sources[identity{"Cluster", cl.Name}]}}
	for _, path := range s.files.Names() {
		v.Files = append(v.Files, fileView{path, string(s.files[path]), s.docs[path]})
	}
	for _, name := range c.Names() {
		m := c.Machines[name]
		v.Machines = append(v.Machines, machineView{Name: name, Role: m.Role, Address: m.Address, Arch: m.Arch, Firmware: m.Firmware, Hostname: m.Hostname, Source: s.sources[identity{"Machine", name}]})
	}
	for _, name := range c.ApplicationNames() {
		app := c.Applications[name]
		item := applicationView{Name: name, Package: app.Package.Name, Version: app.Version, Source: s.sources[identity{"Application", name}]}
		if item.Source != "" {
			item.Machine, _ = app.Values["machine"].(string)
			if _, ok := s.templates[name]; ok && v.CanEdit {
				spec, err := intent.Encode(app)
				if err == nil && publicText(spec) {
					item.TemplateSpec = string(spec)
				}
			}
		}
		v.Applications = append(v.Applications, item)
	}
	if g := c.GitOps; g != nil {
		v.GitOps = gitOpsView{Repository: g.Repository, Branch: g.Branch, Sync: intent.DefaultSync, Workload: intent.DefaultWorkloads}
	}
	return v
}
