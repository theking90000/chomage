package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

const sampleRepo = "ssh://git@git.example.invalid/platform/instance.git"
const appFile = "Access #1, edge.yaml"
const dashboardFile = "district one/another/level/arbitrary/path.yaml"
const siteFile = "operator notes/combined.yaml"
const hidden = "DO_NOT_INCLUDE_IN_RESPONSES"

func sample(t *testing.T) intent.Files {
	t.Helper()
	return intent.Files{
		siteFile: []byte(`apiVersion: chomage.dev/v1
kind: Cluster
metadata: {name: workshop}
spec:
  repository: ` + sampleRepo + `
  charts: oci://registry.example.invalid/team
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
  syncNamespace: sync
  workloadNamespace: apps
  trust:
    talosCA: sha256:` + strings.Repeat("a", 64) + `
    kubernetesCA: sha256:` + strings.Repeat("b", 64) + `
    systemUID: 9d1c26df-b04f-4e16-adf5-5bcfaf045d1f
---
apiVersion: chomage.dev/v1
kind: Machine
metadata: {name: beacon}
spec:
  role: controlplane
  hostname: beacon
  address: 192.0.2.10
  arch: amd64
  firmware: bios
  identity:
    uuid: 59e927e5-2450-46c9-8682-07af5d6e0fd8
    mac: "02:00:00:00:00:10"
    disk: /dev/vda
    bytes: 42949672960
`),
		appFile: []byte(`apiVersion: chomage.dev/v1
kind: Application
metadata: {name: welcome}
spec:
  package: http
  version: 1.0.0
  values:
    machine: beacon
    message: Example
`),
		dashboardFile: []byte(`apiVersion: chomage.dev/v1
kind: Application
metadata: {name: widget}
spec:
  package: dashboard
  version: 1.0.0
  values:
    image:
      repository: registry.example.invalid/team/widget
      digest: sha256:` + strings.Repeat("a", 64) + `
    resources:
      requests:
        memory: 32Mi
    binding: sync/chomage
    git:
      readerSecret: git-reader
      writerSecret: ""
`),
	}
}

func put(t *testing.T, root, path string, data []byte) {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("/usr/bin/git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
	command.Dir = dir
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file"}
	b, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %s: %v %s", args[0], err, b)
	}
	return strings.TrimSpace(string(b))
}

func local(t *testing.T, editable bool) (*dashboard, string) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "bare.git")
	git(t, root, "init", "--bare", "-b", "main", remote)
	work := filepath.Join(root, "source")
	git(t, root, "init", "--template=", "-b", "main", work)
	files := sample(t)
	files["private/recovery.age"] = []byte(hidden)
	files["other/README.md"] = []byte(hidden)
	for path, data := range files {
		put(t, work, path, data)
	}
	git(t, work, "add", "--all")
	git(t, work, "commit", "-m", "Seed the disposable instance")
	git(t, work, "push", remote, "main")
	if !fixture(remote) {
		t.Fatal("rejected plain bare fixture")
	}
	web := filepath.Join(root, "web")
	put(t, web, "index.html", []byte("test document"))
	put(t, web, "assets/app.js", []byte("test script"))
	put(t, web, "assets/app.css", []byte("test stylesheet"))
	put(t, web, "private.pem", []byte(hidden))
	if err := os.Symlink(filepath.Join(work, "private/machine.yaml"), filepath.Join(web, "assets/foreign.js")); err != nil {
		t.Fatal(err)
	}
	filesystem, err := os.OpenRoot(web)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { filesystem.Close() })
	return newDashboard(options{git: repository{local: remote}, web: web, edit: editable}, filesystem), work
}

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

func post(edit editRequest) *http.Request {
	b, _ := json.Marshal(map[string]string{"revision": edit.Revision, "path": edit.Path, "content": edit.Content, "message": edit.Message})
	return request("POST", "/api/commit", "", b)
}

func submit(t *testing.T, d *dashboard, endpoint string, edit editRequest, status int) []byte {
	t.Helper()
	r := post(edit)
	r.URL.Path = "/api/" + endpoint
	r.Header.Set("X-Chomage-CSRF", d.token)
	return response(t, d, r, status)
}

func TestReadOnlySnapshot(t *testing.T) {
	d, _ := local(t, false)
	v := stateFor(t, d)
	if v.CSRF != "" || v.CanEdit || v.Push || v.Instance != "workshop" || v.ObservedAt != "" || len(v.Machines) != 1 || len(v.Applications) != 2 || len(v.Files) != 3 {
		t.Fatal("unexpected dashboard contract")
	}
	if v.Applications[0].Source != appFile || v.Applications[1].Name != "widget" || v.Applications[1].Source != dashboardFile || v.Applications[1].Package != "dashboard" || v.Applications[1].Version != "1.0.0" || v.Cluster["source"] != siteFile || v.Machines[0].Source != siteFile {
		t.Fatal("lost public resource links")
	}
	submit(t, d, "commit", editRequest{}, 403)
	submit(t, d, "validate", editRequest{}, 403)
	for name, status := range map[string]int{"/": 200, "/assets/app.js": 200, "/assets/app.css": 200, "/healthz": 204, "/private.pem": 404, "/assets/foreign.js": 404, "/assets/../index.html": 404, "/assets/%2e%2e/index.html": 404, "/api/state?x=1": 404, "/assets/": 404} {
		response(t, d, request("GET", name, "", nil), status)
	}
}

func TestSameOriginAndCSRF(t *testing.T) {
	d, _ := local(t, true)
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

func TestValidateSingleFileCommitAndConflict(t *testing.T) {
	d, _ := local(t, true)
	remote := d.opt.git.local
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "never")
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_INDEX_FILE", "/unusable/index")
	t.Setenv("PATH", "/unusable")
	state := stateFor(t, d)
	if state.CSRF == "" || !state.CanEdit {
		t.Fatal("missing explicit edit grant")
	}
	old := git(t, remote, "show", "main:"+appFile)
	edit := editRequest{state.Revision, appFile, strings.Replace(old, "Example", "Reviewed", 1) + "\n", "Publish the reviewed message"}
	submit(t, d, "validate", edit, 200)
	if git(t, remote, "rev-parse", "main") != state.Revision {
		t.Fatal("validation mutated main")
	}
	body := submit(t, d, "commit", edit, 200)
	next := git(t, remote, "rev-parse", "main")
	if !bytes.Contains(body, []byte(next)) || next == state.Revision || git(t, remote, "rev-parse", "main^") != state.Revision {
		t.Fatal("incorrect commit parent")
	}
	if git(t, remote, "diff", "--name-only", state.Revision, next) != appFile || git(t, remote, "show", "main:"+appFile) != strings.TrimSpace(edit.Content) {
		t.Fatal("unexpected changed paths")
	}
	if git(t, remote, "log", "-1", "--format=%s") != edit.Message {
		t.Fatal("message changed")
	}
	submit(t, d, "commit", edit, 409)
	submit(t, d, "validate", edit, 409)
	edit.Revision = next
	submit(t, d, "commit", edit, 422)
	edit.Content = strings.Replace(edit.Content, "Reviewed", "Second", 1)
	edit.Message = " \t"
	submit(t, d, "commit", edit, 400)
	if git(t, remote, "rev-parse", "main") != next {
		t.Fatal("invalid request changed main")
	}
}

func TestConcurrentWritesHaveOneWinner(t *testing.T) {
	d, _ := local(t, true)
	state := stateFor(t, d)
	old := git(t, d.opt.git.local, "show", "main:"+appFile)
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for _, message := range []string{"One", "Two"} {
		wg.Go(func() {
			r := post(editRequest{state.Revision, appFile, strings.Replace(old, "Example", message, 1), "Update the public message"})
			r.Header.Set("X-Chomage-CSRF", d.token)
			w := httptest.NewRecorder()
			d.ServeHTTP(w, r)
			codes <- w.Code
		})
	}
	wg.Wait()
	a, b := <-codes, <-codes
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("unexpected statuses %d %d", a, b)
	}
}

func TestUnsafeRemoteDocumentAndBrokenAccessAreSanitized(t *testing.T) {
	d, work := local(t, true)
	put(t, work, appFile, []byte("kind: Secret\npassword: "+hidden+"\n"))
	git(t, work, "add", appFile)
	git(t, work, "commit", "-m", "Simulate an invalid external edit")
	git(t, work, "push", d.opt.git.local, "main")
	response(t, d, request("GET", "/api/state", "", nil), 422)
	d.opt.git.local = filepath.Join(t.TempDir(), hidden)
	response(t, d, request("GET", "/api/state", "", nil), 502)
	response(t, d, request("GET", "/healthz", "", nil), 204)
}

func TestNewApplicationAndSelfReferentialUpdate(t *testing.T) {
	d, _ := local(t, true)
	state := stateFor(t, d)
	path := "a new folder/plan #2.yaml"
	content := strings.Replace(string(sample(t)[appFile]), "name: welcome", "name: extra", 1)
	submit(t, d, "commit", editRequest{state.Revision, path, content, "Add an application declaration"}, 200)
	state = stateFor(t, d)
	if len(state.Applications) != 3 || state.Applications[0].Source != path || state.Applications[0].TemplateSpec == "" || state.Applications[2].TemplateSpec != "" {
		t.Fatal("application or protected template mismatch")
	}
	content = git(t, d.opt.git.local, "show", "main:"+dashboardFile)
	content = strings.Replace(content, "32Mi", "48Mi", 1)
	content = strings.Replace(content, strings.Repeat("a", 64), strings.Repeat("b", 64), 1)
	submit(t, d, "commit", editRequest{state.Revision, dashboardFile, content + "\n", "Increase the memory request and pin a new image"}, 200)
	if git(t, d.opt.git.local, "show", "main:"+dashboardFile) != content {
		t.Fatal("application values were not preserved")
	}
}
