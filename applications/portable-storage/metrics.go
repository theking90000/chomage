package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Pull live observations so a failed listing cannot be mistaken for an empty
// cluster. Never expose repository configuration.
func (s store) metrics(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/metrics" {
		http.NotFound(w, r)
		return
	}
	list, err := s.client.Resource(volumes).List(r.Context(), meta.ListOptions{})
	if err != nil {
		http.Error(w, "inventory unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	s.poolMetrics(w, r.Context())
	for i := range list.Items {
		v, err := decode(&list.Items[i])
		if err != nil {
			continue
		}
		x := v.State
		fmt.Fprintf(w, "portable_volume_phase{volume=%q,phase=%q} 1\n", v.Name, x.Phase)
		fmt.Fprintf(w, "portable_volume_last_backup_timestamp_seconds{volume=%q} %d\n", v.Name, x.Completed)
		fmt.Fprintf(w, "portable_volume_reservations{volume=%q} %d\n", v.Name, len(x.Reservations))
		fmt.Fprintf(w, "portable_volume_quarantined_copies{volume=%q} %d\n", v.Name, len(x.Quarantine))
		fmt.Fprintf(w, "portable_volume_unreachable_since_seconds{volume=%q} %d\n", v.Name, x.Lost)
	}
}

// A pool reports its backing filesystem. Multiple pools can share one device.
// A missing report must not suppress independent volume observations.
func (s store) poolMetrics(w http.ResponseWriter, ctx context.Context) {
	samples, err := s.capacitySamples(ctx, time.Now().Unix())
	if err != nil {
		log.Printf("pool metrics: get ConfigMap %s/capacity: %s", namespace, apierrors.ReasonForError(err))
		return
	}
	if len(samples) == 0 {
		return
	}
	list, err := s.client.Resource(pools).List(ctx, meta.ListOptions{})
	if err != nil {
		log.Printf("pool metrics: list StoragePools: %s", apierrors.ReasonForError(err))
		return
	}
	for i := range list.Items {
		p := &list.Items[i]
		node := str(p, "spec", "machine")
		m, ok := samples[node+"/"+string(p.GetUID())]
		if !ok || !ready(p) {
			continue
		}
		fmt.Fprintf(w, "portable_pool_filesystem_available_bytes{node=%q,pool=%q} %d\n", node, p.GetName(), m.Free)
		fmt.Fprintf(w, "portable_pool_filesystem_size_bytes{node=%q,pool=%q} %d\n", node, p.GetName(), m.Total)
	}
}

func (s store) serveMetrics(ctx context.Context) {
	h := &http.Server{Addr: ":9808", Handler: http.HandlerFunc(s.metrics), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second}
	go func() { <-ctx.Done(); _ = h.Close() }()
	if err := h.ListenAndServe(); err != http.ErrServerClosed {
		log.Printf("metrics: %v", err)
	}
}
