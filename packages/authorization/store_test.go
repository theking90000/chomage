package authorization

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/client-go/rest"
)

// Simulate only the conditional storage boundary, including a lost reply.
type storage struct {
	sync.Mutex
	current record
	writes  int
	lose    bool
}

func (s *storage) RoundTrip(req *http.Request) (*http.Response, error) {
	s.Lock()
	defer s.Unlock()
	status := 200
	if req.URL.RawQuery != "" {
		return nil, ErrConflict
	}
	if req.Method != "GET" {
		var next record
		if json.NewDecoder(req.Body).Decode(&next) != nil {
			return nil, ErrEvidence
		}
		if next.Metadata.ResourceVersion != s.current.Metadata.ResourceVersion {
			status = 409
		} else {
			s.writes++
			next.Metadata.UID = "pinned"
			next.Metadata.ResourceVersion = fmt.Sprint(s.writes)
			if strings.HasSuffix(req.URL.Path, "/status") {
				next.Spec = s.current.Spec
			} else {
				next.Status = s.current.Status
			}
			s.current = next
			if s.lose {
				return nil, io.ErrUnexpectedEOF
			}
		}
	}
	b, _ := json.Marshal(s.current)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(b)), Request: req}, nil
}

func TestClaim(t *testing.T) {
	ctx := t.Context()
	backend := &storage{}
	cfg := &rest.Config{Host: "https://authority.invalid", Transport: backend, QPS: -1}
	setup, err := NewStore(cfg, "home", "authority", "", direct, false)
	if err != nil {
		t.Fatal(err)
	}
	set := ApprovalSet{"home", "owner", 1, []Root{}}
	uid, err := setup.Initialize(ctx, document(t, set))
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(cfg, "home", "authority", uid, direct, true)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := store.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	review := Review{"actor", "session", read, []byte("plan")}
	confirm, err := review.Confirmation(initial.Policy(), now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	d := document(t, confirm)
	altered := review
	altered.Session = "replacement"
	if store.Claim(ctx, initial, direct, d, altered, clock) == nil {
		t.Fatal("wrong session")
	}
	var wg sync.WaitGroup
	var won atomic.Int32
	for range 2 {
		wg.Go(func() {
			if store.Claim(ctx, initial, direct, d, review, clock) == nil {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatal("claim winners", won.Load())
	}
	current, err := store.Read(ctx)
	if err != nil || store.Claim(ctx, current, direct, d, review, clock) == nil {
		t.Fatal("spent claim")
	}
	unchanged, err := store.Activate(ctx, current, document(t, set), nil)
	if err != nil || unchanged.record.Status == nil || backend.writes != 2 {
		t.Fatal("no-op lost claims")
	}
	set.Revision++
	next, err := store.Activate(ctx, current, document(t, set), map[string]bool{})
	if err != nil || next.record.Status.Revision != 1 {
		t.Fatal("activation")
	}
	if store.Claim(ctx, next, direct, d, review, clock) == nil {
		t.Fatal("stale confirmation")
	}
	confirm, err = review.Confirmation(next.Policy(), now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	d = document(t, confirm)
	backend.lose = true
	if store.Claim(ctx, next, direct, d, review, clock) == nil {
		t.Fatal("lost response authorized dispatch")
	}
	current, err = store.Read(ctx)
	if err != nil || current.record.Status.Revision != 2 || len(current.record.Status.Claimed) != 1 ||
		current.record.Status.Claimed[0] != confirm.ID || store.Claim(ctx, current, direct, d, review, clock) == nil || backend.writes != 4 {
		t.Fatal("incorrect retry or claim reset")
	}
}
