package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

func grafanaValues(w *wizard) (spec, error) {
	values := spec{"storageClassName": w.ask("Grafana StorageClass name", "")}
	if domain := strings.TrimSpace(w.read("HTTPS domain (empty for internal access)", false)); domain != "" {
		values["ingress"] = spec{"domain": domain, "edge": w.ask("Edge name", "internet")}
	}
	fmt.Fprintln(w.out, "When restoring Grafana, reuse the original encryption Credential.")
	values["credentialsRef"] = spec{"name": w.ask("Encryption key Credential name", "grafana-encryption")}
	values["adminPasswordRef"] = spec{"name": w.ask("Initial admin password Credential name", "grafana-admin")}
	if w.err != nil {
		return nil, w.err
	}
	return values, checkGrafana(w, values, true)
}

func checkGrafana(w *wizard, values spec, generate bool) error {
	class, _ := values["storageClassName"].(string)
	if len(validation.IsDNS1123Subdomain(class)) != 0 {
		return errors.New("Package/grafana: invalid storageClassName")
	}
	if raw, present := values["ingress"]; present {
		ingress, ok := raw.(spec)
		if !ok {
			return errors.New("Package/grafana: expected ingress.domain and optional ingress.edge")
		}
		for field, v := range ingress {
			s, ok := v.(string)
			if ok && ((field == "edge" && len(validation.IsDNS1123Subdomain(s)) == 0) ||
				(field == "domain" && (s == "" || len(s) <= 253 && grafanaDomain.MatchString(s)))) {
				continue
			}
			return fmt.Errorf("Package/grafana: invalid ingress.%s", field)
		}
	}
	key, _ := values["credentialsRef"].(spec)
	password, _ := values["adminPasswordRef"].(spec)
	keyName, _ := key["name"].(string)
	passwordName, _ := password["name"].(string)
	if keyName == passwordName || len(validation.IsDNS1123Subdomain(keyName)) != 0 || len(validation.IsDNS1123Subdomain(passwordName)) != 0 {
		return errors.New("Package/grafana: set credentialsRef.name and adminPasswordRef.name to distinct Credential names")
	}
	for _, name := range []string{keyName, passwordName} {
		if generate {
			if err := w.ensureSharedCredential(name); err != nil {
				return err
			}
		} else if _, err := w.Get(id("credentials", "Credential", name)); err != nil {
			return fmt.Errorf("Package/grafana: check Credential/%s: %w", name, err)
		}
	}
	return nil
}

var grafanaDomain = regexp.MustCompile(`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?[.])+[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`)
