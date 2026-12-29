package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"time"

	wh "github.com/cert-manager/cert-manager/pkg/acme/webhook/apis/acme/v1alpha1"
	"github.com/theking90000/chomage/applications/dns/names"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

type solver struct{ api dynamic.ResourceInterface }

func (solver) Name() string                                   { return "dnsbinding" }
func (solver) Initialize(*rest.Config, <-chan struct{}) error { return nil }
func (s solver) Present(req *wh.ChallengeRequest) error       { return s.apply(req, true) }
func (s solver) CleanUp(req *wh.ChallengeRequest) error       { return s.apply(req, false) }

const manager = "certs.chomage.dev/solver"

func (s solver) apply(req *wh.ChallengeRequest, present bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fqdn := names.Canonical(req.ResolvedFQDN)
	if !strings.HasPrefix(fqdn, "_acme-challenge.") || req.Key == "" {
		return fmt.Errorf("invalid DNS-01 challenge")
	}
	// The webhook request UID changes on retries and cleanup.
	digest := sha256.Sum256([]byte(fqdn + "\x00" + req.Key))
	name := fmt.Sprintf("acme-%x", digest[:24])
	spec := map[string]any{"name": fqdn, "record": map[string]any{"type": "TXT", "value": req.Key}}
	obj, err := s.api.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if !present {
			return nil
		}
		obj = &u.Unstructured{Object: map[string]any{"apiVersion": "dns.chomage.dev/v1", "kind": "DNSBinding", "spec": spec}}
		obj.SetName(name)
		obj.SetLabels(map[string]string{manager: "dnsbinding"})
		_, err = s.api.Create(ctx, obj, metav1.CreateOptions{})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
		obj, err = s.api.Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return err
	}
	if obj.GetLabels()[manager] != "dnsbinding" || !reflect.DeepEqual(obj.Object["spec"], spec) {
		return fmt.Errorf("DNSBinding/%s ownership or record mismatch", name)
	}
	if present {
		if obj.GetDeletionTimestamp() != nil {
			return fmt.Errorf("DNSBinding/%s terminating", name)
		}
		return nil
	}
	uid, rv := obj.GetUID(), obj.GetResourceVersion()
	err = s.api.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
