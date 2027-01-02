package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestFreshPoolMetrics(t *testing.T) {
	s := server{node: "a", store: testStore(t, testVolume(), testPool("a"), capacityMap("a"))}
	scrape := func() string {
		rec := httptest.NewRecorder()
		s.metrics(rec, httptest.NewRequest("GET", "/metrics", nil))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "portable_volume_phase") {
			t.Fatal(rec.Body)
		}
		return rec.Body.String()
	}
	for _, want := range []string{`portable_pool_filesystem_available_bytes{node="a",pool="a"} 10737418240`, `portable_pool_filesystem_size_bytes{node="a",pool="a"} 10737418240`} {
		if !strings.Contains(scrape(), want) {
			t.Fatal(want)
		}
	}
	for _, report := range []map[string]sample{
		{"a": {1, 100, 200, time.Now().Unix() - 31}},
		{"previous-uid": {1, 100, 200, time.Now().Unix()}},
	} {
		if err := s.reportCapacity(t.Context(), report); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(scrape(), "portable_pool_") {
			t.Fatal("obsolete sample exported")
		}
	}
	if err := s.client.Resource(capacities).Namespace(namespace).Delete(t.Context(), "capacity", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(scrape(), "portable_pool_") {
		t.Fatal("missing report exported as pool capacity")
	}
}
