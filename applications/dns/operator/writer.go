package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/applications/dns/operator/evidence"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
	"github.com/theking90000/chomage/applications/dns/operator/webhook"
)

var errKey = errors.New("DNS credential unavailable or changed")
var errPublish = errors.New("DNS publication could not be confirmed")

type writer struct {
	directory string
	read      func(context.Context, evidence.Zone, []byte) (evidence.Zone, []evidence.Set, string, error)
	apply     func(context.Context, evidence.Zone, []byte, string, []evidence.Set, []evidence.Set) error
}

var externalDNS = writer{"/var/run/dns/credentials", webhook.Read, webhook.Apply}

// The projected volume contains only approved Keys. Never use a provider or
// a domain from a declaration to construct a path or a network endpoint.
func (w writer) credential(key string) ([]byte, error) {
	if !strings.HasPrefix(key, "opaque-") || len(validation.IsDNS1035Label(key)) != 0 {
		return nil, errKey
	}
	b, err := os.ReadFile(filepath.Join(w.directory, key))
	if err != nil || len(b) == 0 || len(b) > 65536 {
		return nil, errKey
	}
	return b, nil
}

func (w writer) observe(ctx context.Context, want evidence.Zone, key string) (observation, error) {
	if !evidence.ValidInstallationID(want.InstallationID) || !evidence.ValidProvider(want.Provider) || !evidence.ValidDomain(want.Domain) {
		return observation{}, errEvidence
	}
	b, err := w.credential(key)
	if err != nil {
		return observation{}, err
	}
	defer clear(b)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	z, records, revision, err := w.read(ctx, want, b)
	if err != nil || z.Validate() != nil || z.Provider != want.Provider || z.InstallationID != want.InstallationID || z.Domain != want.Domain || want.ZoneID != "" && z.ZoneID != want.ZoneID || records == nil || revision == "" {
		return observation{}, errEvidence
	}
	return observation{Zone: z, Records: records, revision: revision, credential: sha256.Sum256(b)}, nil
}

func pair(z evidence.Zone, k plan.Key, targets []string) []evidence.Set {
	marker := []string{}
	if len(targets) > 0 {
		marker = append(marker, z.MarkerValue(k.Domain, k.Type))
	}
	return []evidence.Set{{Domain: k.Domain, Type: k.Type, Targets: append([]string{}, targets...)}, {Domain: evidence.MarkerName(k.Domain, k.Type), Type: "TXT", Targets: marker}}
}

// The adapter rechecks the full provider revision and makes one attempt.
// A subsequent pass observes the result, including after a lost response.
func (w writer) publish(ctx context.Context, key string, o observation, k plan.Key, old, next []string) error {
	b, err := w.credential(key)
	if err != nil {
		return err
	}
	defer clear(b)
	if sha256.Sum256(b) != o.credential {
		return errKey
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := w.apply(ctx, o.Zone, b, o.revision, pair(o.Zone, k, old), pair(o.Zone, k, next)); err != nil {
		return errPublish
	}
	return nil
}
