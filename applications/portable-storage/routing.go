package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	admission "k8s.io/api/admission/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Admission precedes scheduling. Read only the storage identity here, leaving
// placement, repository readiness and reservations to the scheduler plugin.
func (s store) portablePod(ctx context.Context, ns string, pod *core.Pod) (bool, error) {
	if pod.Spec.SchedulerName != "" && pod.Spec.SchedulerName != core.DefaultSchedulerName {
		return false, nil
	}
	for _, v := range pod.Spec.Volumes {
		var class string
		switch {
		case v.PersistentVolumeClaim != nil:
			pvc, err := s.client.Resource(claims).Namespace(ns).Get(ctx, v.PersistentVolumeClaim.ClaimName, meta.GetOptions{})
			if err != nil {
				return false, err
			}
			// A bound volume can outlive its StorageClass. Match store.claim.
			if name := str(pvc, "spec", "volumeName"); name != "" {
				pv, err := s.get(ctx, pvs, name)
				if err != nil {
					return false, err
				}
				if str(pv, "spec", "csi", "driver") == driver {
					return true, nil
				}
				continue
			}
			class = str(pvc, "spec", "storageClassName")
		case v.Ephemeral != nil && v.Ephemeral.VolumeClaimTemplate != nil:
			// The ephemeral controller creates this claim only after Pod admission.
			if name := v.Ephemeral.VolumeClaimTemplate.Spec.StorageClassName; name != nil {
				class = *name
			}
		}
		if class == "" {
			continue
		}
		sc, err := s.get(ctx, classes, class)
		if err != nil {
			return false, err
		}
		if str(sc, "provisioner") == driver {
			return true, nil
		}
	}
	return false, nil
}

func (s store) route(w http.ResponseWriter, r *http.Request) {
	var review admission.AdmissionReview
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&review); err != nil || review.Request == nil {
		http.Error(w, "invalid AdmissionReview", http.StatusBadRequest)
		return
	}
	req := review.Request
	response := &admission.AdmissionResponse{UID: req.UID, Allowed: true}
	if req.Operation == admission.Create && req.Resource.Group == "" && req.Resource.Resource == "pods" && req.SubResource == "" {
		var pod core.Pod
		if err := json.Unmarshal(req.Object.Raw, &pod); err != nil {
			http.Error(w, "invalid Pod", http.StatusBadRequest)
			return
		}
		portable, err := s.portablePod(r.Context(), req.Namespace, &pod)
		if err != nil {
			// A Pod cannot change schedulers later. Let its owner retry after the
			// PVC and StorageClass exist rather than permanently bypassing Reserve.
			response.Allowed = false
			response.Result = &meta.Status{Message: fmt.Sprintf("cannot resolve portable storage: %v", err)}
		} else if portable {
			patch := admission.PatchTypeJSONPatch
			response.PatchType = &patch
			response.Patch = []byte(`[{"op":"add","path":"/spec/schedulerName","value":"portable"}]`)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(admission.AdmissionReview{TypeMeta: meta.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"}, Response: response})
}

func (s store) serveRouting(ctx context.Context) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /route", s.route)
	h := &http.Server{Addr: ":8443", Handler: mux, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			// Reopen the projected Secret after certificate rotation.
			cert, err := tls.LoadX509KeyPair("/routing/tls.crt", "/routing/tls.key")
			return &cert, err
		}}}
	go func() { <-ctx.Done(); _ = h.Close() }()
	if err := h.ListenAndServeTLS("", ""); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
