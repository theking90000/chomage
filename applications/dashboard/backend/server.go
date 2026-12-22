package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
)

type dashboard struct {
	connect   func(context.Context) (connection, error)
	reviewed  editRequest
	pending   transaction
	web       *os.Root
	token     string
	operation chan struct{}
}

func newDashboard(web *os.Root, edit bool) *dashboard {
	d := &dashboard{connect: connect, web: web, operation: make(chan struct{}, 1)}
	if edit {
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

// Reject duplicate, unknown and case-folded keys. The editor sends only three strings.
func decodeEdit(reader io.Reader) (editRequest, bool) {
	var edit editRequest
	decoder := json.NewDecoder(reader)
	fields := map[string]*string{"revision": &edit.Revision, "content": &edit.Content, "path": &edit.Path}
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
		if len(tokens) != 1 || tokens[0] == "" || subtle.ConstantTimeCompare([]byte(tokens[0]), []byte(d.token)) != 1 {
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
		if !ok || !oidPattern.MatchString(edit.Revision) || len(edit.Path) > 128 || !publicText([]byte(edit.Content)) {
			failure(w, 400, "Invalid resource or revision.")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	// Serialize access to the pending preview. The editor checks the approval,
	// revision, and current authorizations again on every submission.
	select {
	case d.operation <- struct{}{}:
		defer func() { <-d.operation }()
	case <-ctx.Done():
		failure(w, 503, "The dashboard is busy. Retry shortly.")
		return
	}

	c, err := d.connect(ctx)
	if err != nil {
		failure(w, 503, errBinding.Error())
		return
	}
	defer c.client.CloseIdleConnections()
	if c.kube.client != nil {
		defer c.kube.client.CloseIdleConnections()
	}
	if commit {
		if edit != d.reviewed || d.pending.Approval == "" {
			failure(w, 409, "Validate this exact draft before committing.")
			return
		}
		tx := d.pending
		d.pending = transaction{}
		d.reviewed = editRequest{}
		var receipt struct {
			Revision string `json:"revision"`
			Changed  bool   `json:"changed"`
		}
		status := c.call(ctx, "transactions", &tx, &receipt)
		if status != 200 || !receipt.Changed || !oidPattern.MatchString(receipt.Revision) || receipt.Revision == edit.Revision {
			editorFailure(w, status)
			return
		}
		answer(w, 200, map[string]any{"valid": true, "revision": receipt.Revision})
		return
	}
	var collection collection
	status := c.call(ctx, "resources", nil, &collection)
	if status != 200 || !oidPattern.MatchString(collection.Revision) {
		editorFailure(w, status)
		return
	}
	s := readSnapshot(collection.Resources)
	if reading {
		state := s.view(collection.Revision, d.token)
		if c.kube.client != nil {
			scope := grant{Reference: coreapi.DefaultSync + "/chomage", Target: coreapi.DefaultWorkloads}
			if _, live, err := c.kube.binding(ctx, scope.Reference); err == nil && live.Repository == state.GitOps.Repository && live.Workload == scope.Target {
				state.GitOps = live
				if live.Applied != state.Revision && live.Ready != nil && *live.Ready {
					state.GitOps.Ready = nil
				}
			}
			c.kube.applications(ctx, state.Applications, scope, s.applications)
		}
		answer(w, 200, state)
		return
	}
	if edit.Revision != collection.Revision {
		editorFailure(w, 409)
		return
	}
	op, after, err := s.prepare(edit)
	if err != nil {
		failure(w, 422, err.Error())
		return
	}
	tx := transaction{Base: edit.Revision, Operations: []transactions.Operation{op}}
	var planned preview
	status = c.call(ctx, "transactions/preview", &tx, &planned)
	if status != 200 {
		editorFailure(w, status)
		return
	}
	if planned.Base != edit.Revision || planned.Approval == "" || len(planned.Changes) != 1 ||
		planned.Changes[0].ResourceID != op.Identity() ||
		!sameSpec(planned.Changes[0].Before, s.specs[edit.Path]) || !sameSpec(planned.Changes[0].After, after) {
		failure(w, 422, "Editor preview differs from the requested change.")
		return
	}
	tx.Approval = planned.Approval
	d.reviewed, d.pending = edit, tx
	answer(w, 200, map[string]any{"valid": true})
}

func editorFailure(w http.ResponseWriter, status int) {
	switch status {
	case 403:
		failure(w, status, "Editor access denied.")
	case 409:
		failure(w, status, "Refresh and review the current revision.")
	case 400, 422:
		failure(w, 422, "Check the Application and its references.")
	default:
		failure(w, 502, "Cannot confirm editor operation. Check the Git revision before retrying.")
	}
}

type fileView struct {
	ReadOnly  bool       `json:"readOnly"`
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
	Namespace    string `json:"namespace,omitempty"`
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
	Files        []fileView        `json:"files"`
	Machines     []machineView     `json:"machines"`
	Applications []applicationView `json:"applications"`
	Cluster      map[string]string `json:"cluster"`
	GitOps       gitOpsView        `json:"gitops"`
	ObservedAt   string            `json:"observedAt"`
	Blockers     []any             `json:"blockers"`
	Changes      []any             `json:"changes"`
}

func (s snapshot) view(revision, token string) stateView {
	cl := s.cluster
	v := stateView{Instance: s.clusterName, Revision: revision, CSRF: token, CanEdit: token != "",
		Files: []fileView{}, Machines: []machineView{}, Applications: []applicationView{}, Blockers: []any{}, Changes: []any{},
		Cluster: map[string]string{"talos": cl.Talos, "kubernetes": cl.Kubernetes, "flux": cl.Flux, "source": s.sources[distribution.ID("Cluster", s.clusterName)]}}
	for _, path := range s.files.Names() {
		v.Files = append(v.Files, fileView{s.docs[path][0].Kind != "Application", path, string(s.files[path]), s.docs[path]})
	}
	for _, name := range slices.Sorted(maps.Keys(s.machines)) {
		m := s.machines[name]
		v.Machines = append(v.Machines, machineView{Name: name, Role: m.Role, Address: m.Address, Arch: m.Arch, Firmware: m.Firmware, Hostname: m.Hostname, Source: s.sources[distribution.ID("Machine", name)]})
	}
	for _, name := range slices.Sorted(maps.Keys(s.applications)) {
		app := s.applications[name]
		item := applicationView{Name: name, Namespace: app.Namespace, Package: app.Package.Name, Version: app.Version, Source: s.sources[distribution.ID("Application", name)]}
		if item.Source != "" {
			item.Machine, _ = app.Values["machine"].(string)
			if _, ok := s.templates[name]; ok && v.CanEdit {
				app.Namespace = ""
				spec, err := resources.Encode(app)
				if err == nil && publicText(spec) {
					item.TemplateSpec = string(spec)
				}
			}
		}
		v.Applications = append(v.Applications, item)
	}
	if repo, err := coreapi.SSHRepository(cl.Repository); err == nil {
		v.GitOps = gitOpsView{Repository: repo, Branch: "main", Sync: coreapi.DefaultSync, Workload: coreapi.DefaultWorkloads}
	}
	return v
}
