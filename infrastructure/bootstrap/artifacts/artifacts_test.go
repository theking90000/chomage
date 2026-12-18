package artifacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Checksums from upstream sha256sum.txt, byte lengths from GitHub release
// metadata and HEAD responses, and child digests from the OCI index.
func TestCatalogue(t *testing.T) {
	for _, tc := range []struct {
		arch                        string
		kernelSize, initSize        int64
		kernelHash, initHash, image string
	}{
		{"amd64", 19374592, 96710144,
			"c5538f6efa67fd3315710557942823bcb46e10b50da2394fa73711643071f3d3",
			"fb0bc89cf7010243f0a361c6037aa0be5c8a877272540e0164aefdb7098eaa83",
			"5509544dd47cae11637fc0f24d4373dddd1c35b586cee8c66edb52ba50ad2788"},
		{"arm64", 19227136, 86896653,
			"a42a77e80ad8449e0339d2d8284b8b04f0354abb453c3f589e427ca52e668bea",
			"cda7beef3a175f3ea35565475a1bc635f7140bf18c20a08acce39e6b0e153d47",
			"1ce8874025e57d7fd2ed4f26e8ad4c0acdbf2f9edcf06103c6b12f357e321a1a"},
	} {
		r, err := Select("v1.14.8", tc.arch)
		if err != nil || r.Version != "v1.14.8" || r.Arch != tc.arch {
			t.Fatal(err)
		}
		wantK, wantI := "vmlinuz-"+tc.arch, "initramfs-"+tc.arch+".xz"
		base := "https://github.com/siderolabs/talos/releases/download/v1.14.8/"
		if r.Kernel != (Asset{wantK, base + wantK, tc.kernelSize, tc.kernelHash}) || r.Initramfs != (Asset{wantI, base + wantI, tc.initSize, tc.initHash}) ||
			!r.Kernel.pinned() || !r.Initramfs.pinned() {
			t.Fatal("release metadata mismatch")
		}
		repo := "factory.talos.dev/metal-installer/376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba@sha256:"
		if r.Installer != repo+tc.image || r.InstallerIndex != repo+"7d226f055d7d7ef57d3334960fa770a0e88f385442c3c3bae2bca86b258c4b5d" {
			t.Fatal("unexpected installer")
		}
	}
	for _, input := range [][2]string{{"latest", "amd64"}, {"v1.14.7", "arm64"}, {Version, "x86_64"}, {Version, "arm"}} {
		if _, err := Select(input[0], input[1]); !errors.Is(err, ErrUnsupported) {
			t.Fatal("unpinned release")
		}
	}
}

func TestOfflineAndModifiedAssets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	r, _ := Select(Version, "amd64")
	if _, err := Open(t.Context(), dir, r.Kernel); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, modify := range []func(*Asset){
		func(a *Asset) { a.Name = "../other" }, func(a *Asset) { a.Size-- },
		func(a *Asset) { a.SHA256 = strings.ToUpper(a.SHA256) }, func(a *Asset) { a.URL += "/other" },
	} {
		a := r.Kernel
		modify(&a)
		if _, err := Fetch(t.Context(), dir, a); !errors.Is(err, ErrUnpinned) {
			t.Fatal(err)
		}
		if _, err := Open(t.Context(), dir, a); !errors.Is(err, ErrUnpinned) {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("touched cache")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

const payload = "simulated\x00release"
const signedURL = "https://release-assets.githubusercontent.com/github-production-release-asset/109451092/ef2aa80d-db53-425e-b920-c93e9a1f0eb4?sig=DO-NOT-PRINT"

func synthetic() Asset {
	digest := sha256.Sum256([]byte(payload))
	return asset("vmlinuz-amd64", int64(len(payload)), hex.EncodeToString(digest[:]))
}

func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, ContentLength: -1, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func redirect(location string) *http.Response {
	r := response("")
	r.StatusCode = 302
	r.Header.Set("Location", location)
	return r
}
func offline(*http.Request) (*http.Response, error) { panic("unexpected download") }

func TestDownloadThenOpenOffline(t *testing.T) {
	a := synthetic()
	dir := filepath.Join(t.TempDir(), "nested", "private")
	calls := 0
	tr := transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "GET" || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" || req.Header.Get("Referer") != "" || req.Header.Get("Accept-Encoding") != "identity" {
			t.Fatal("unexpected HTTP credentials or encoding")
		}
		switch calls {
		case 1:
			if req.URL.String() != a.URL {
				t.Fatal("wrong asset URL")
			}
			return redirect(signedURL), nil
		case 2:
			if req.URL.String() != signedURL {
				t.Fatal("changed CDN URL")
			}
			r := response(payload)
			r.ContentLength = a.Size
			return r, nil
		}
		t.Fatal("extra request")
		return nil, nil
	})
	path, err := fetch(t.Context(), dir, a, tr)
	if err != nil || path != filepath.Join(dir, Version, a.Name) || calls != 2 {
		t.Fatal(path, err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0400 || info.Size() != a.Size {
		t.Fatal("invalid cache entry")
	}
	if got, err := fetch(t.Context(), dir, a, transport(offline)); err != nil || got != path {
		t.Fatal("cache not reused", err)
	}
	root, err := cache(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := verified(t.Context(), root, a)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || string(data) != payload {
		t.Fatal("descriptor was not verified and rewound")
	}
}

func TestFailureLeavesNoPartials(t *testing.T) {
	for _, kind := range []string{"digest", "short", "long", "length", "encoding", "partial", "range", "error", "cancel", "redirect-chain", "http", "other-host", "userinfo", "other-repo", "no-signature"} {
		t.Run(kind, func(t *testing.T) {
			a := synthetic()
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			tr := transport(func(req *http.Request) (*http.Response, error) {
				calls++
				r := response(payload)
				switch kind {
				case "digest":
					r = response(strings.ToUpper(payload))
				case "short":
					r = response(payload[1:])
				case "long":
					r = response(payload + "x")
				case "length":
					r.ContentLength = a.Size + 1
				case "encoding":
					r.Header.Set("Content-Encoding", "gzip")
				case "partial":
					r.StatusCode = 206
				case "range":
					r.Header.Set("Content-Range", "bytes 0-5/10")
				case "error":
					return nil, errors.New("DO-NOT-PRINT")
				case "cancel":
					cancel()
				case "redirect-chain":
					r = redirect(signedURL)
				case "http":
					r = redirect(strings.Replace(signedURL, "https:", "http:", 1))
				case "other-host":
					r = redirect(strings.Replace(signedURL, "githubusercontent.com", "githubusercontent.com.invalid", 1))
				case "userinfo":
					r = redirect(strings.Replace(signedURL, "//", "//user:pass@", 1))
				case "other-repo":
					r = redirect(strings.Replace(signedURL, "109451092", "1", 1))
				case "no-signature":
					u, _, _ := strings.Cut(signedURL, "?")
					r = redirect(u)
				}
				return r, nil
			})
			path, err := fetch(ctx, dir, a, tr)
			if err == nil || path != "" || strings.Contains(err.Error(), "DO-NOT-PRINT") {
				t.Fatal("unverified result or unsafe error")
			}
			if kind == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost")
			}
			if calls > 1 && (kind != "redirect-chain" || calls > 2) {
				t.Fatal("followed unsafe redirect")
			}
			files, err := os.ReadDir(filepath.Join(dir, Version))
			if err != nil || len(files) != 0 {
				t.Fatal("left a partial file")
			}
		})
	}
}

func TestRejectUnsafeCache(t *testing.T) {
	for _, kind := range []string{"directory-link", "parent-link", "version-link", "entry-link", "hardlink", "writable", "executable", "fifo", "modified", "truncated"} {
		t.Run(kind, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "cache")
			base := filepath.Join(dir, Version)
			a := synthetic()
			if err := os.MkdirAll(base, 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(parent, "elsewhere")
			if err := os.WriteFile(outside, []byte(payload), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(base, a.Name)
			var err error
			switch kind {
			case "parent-link":
				p := filepath.Join(parent, "alias")
				err = os.Symlink(parent, p)
				dir = filepath.Join(p, "cache")
			case "directory-link":
				alias := filepath.Join(parent, "alias")
				err = os.Symlink(dir, alias)
				dir = alias
			case "version-link":
				dir = filepath.Join(parent, "new")
				if err = os.Mkdir(dir, 0700); err == nil {
					err = os.Symlink(base, filepath.Join(dir, Version))
				}
			case "entry-link":
				err = os.Symlink(outside, path)
			case "hardlink":
				err = os.Link(outside, path)
			case "writable":
				err = os.Chmod(base, 0777)
			case "executable":
				err = os.WriteFile(path, []byte(payload), 0700)
			case "fifo":
				err = syscall.Mkfifo(path, 0600)
			case "modified":
				err = os.WriteFile(path, bytes.ToUpper([]byte(payload)), 0600)
			case "truncated":
				err = os.WriteFile(path, []byte(payload[1:]), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			want := ErrCache
			if kind == "modified" || kind == "truncated" {
				want = ErrIntegrity
			}
			if _, err := fetch(t.Context(), dir, a, transport(offline)); !errors.Is(err, want) {
				t.Fatalf("expected %v, got %v", want, err)
			}
			if b, err := os.ReadFile(outside); err != nil || string(b) != payload {
				t.Fatal("changed another file")
			}
		})
	}
}

func TestConcurrentFetch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	a := synthetic()
	const n = 4
	started, release, done := make(chan struct{}, n), make(chan struct{}), make(chan error, n)
	tr := transport(func(*http.Request) (*http.Response, error) {
		started <- struct{}{}
		select {
		case <-release:
			return response(payload), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	for range n {
		go func() { _, err := fetch(ctx, dir, a, tr); done <- err }()
	}
	for range n {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("concurrent operations stalled")
		}
	}
	close(release)
	for range n {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(filepath.Join(dir, Version))
	if err != nil || len(files) != 1 || files[0].Name() != a.Name {
		t.Fatal("unexpected cache entries")
	}
}

func TestNeverOverwriteCompetingFile(t *testing.T) {
	dir := t.TempDir()
	a := synthetic()
	path := filepath.Join(dir, Version, a.Name)
	tr := transport(func(*http.Request) (*http.Response, error) {
		if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
			t.Fatal(err)
		}
		return response(payload), nil
	})
	if _, err := fetch(t.Context(), dir, a, tr); !errors.Is(err, ErrIntegrity) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "other" {
		t.Fatal("overwrote a competing file")
	}
}

type countingBody struct {
	n      int64
	closed bool
}

func (b *countingBody) Read(p []byte) (int, error) {
	b.n += int64(len(p))
	clear(p)
	return len(p), nil
}
func (b *countingBody) Close() error { b.closed = true; return nil }

func TestBoundedUnknownLength(t *testing.T) {
	a := synthetic()
	body := new(countingBody)
	tr := transport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: -1, Body: body}, nil
	})
	_, err := fetch(t.Context(), t.TempDir(), a, tr)
	if !errors.Is(err, ErrIntegrity) || body.n != a.Size+1 || !body.closed {
		t.Fatal("unbounded HTTP response")
	}
}

func TestDirectoryReplacementCannotRedirectResult(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, Version)
	a := synthetic()
	tr := transport(func(*http.Request) (*http.Response, error) {
		if err := os.Rename(cachePath, filepath.Join(dir, "moved")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(cachePath, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cachePath, a.Name), []byte("DO-NOT-USE"), 0600); err != nil {
			t.Fatal(err)
		}
		return response(payload), nil
	})
	path, err := fetch(t.Context(), dir, a, tr)
	if path != "" || !errors.Is(err, ErrCache) {
		t.Fatal("returned an unverified path after directory replacement")
	}
}

func TestCancellationPrecedesCacheAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := filepath.Join(t.TempDir(), "missing")
	r, _ := Select(Version, "arm64")
	if _, err := Open(ctx, dir, r.Kernel); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := Fetch(ctx, dir, r.Initramfs); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created cache after cancellation")
	}
}
