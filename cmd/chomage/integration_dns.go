package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/dns/names"
	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

func addDNS(w *wizard) error {
	w.stem = "dns"
	key := id("packages", "Package", "dns")
	pkg, err := w.Get(key)
	if errors.Is(err, editor.ErrNotFound) {
		fields, err := w.chart("dns")
		if err != nil {
			return err
		}
		var credentials []string
		for {
			name, err := dnsCredential(w, "")
			if err != nil {
				return err
			}
			if slices.Contains(credentials, name) {
				return fmt.Errorf("duplicate Credential/%s", name)
			}
			credentials = append(credentials, name)
			if !w.yes("Allow another Credential?", false) {
				break
			}
		}
		fields["values"] = spec{"credentials": credentials}
		fmt.Fprintln(w.out, "After the DNS CRDs are installed, run chomage add dns to declare a Domain or DNSBinding.")
		return w.add(key, fields)
	}
	if err != nil {
		return err
	}
	if pkg.Spec()["chart"] != "dns" {
		return errors.New("unexpected Package/dns chart")
	}
	kind := w.ask("Add domain or binding", "domain")
	switch kind {
	case "domain":
		name := names.Canonical(w.ask("Zone name", ""))
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return errors.New("invalid domain")
		}
		provider := w.ask("ExternalDNS provider", "cloudflare")
		if provider == "" {
			return errors.New("missing provider")
		}
		values, _ := pkg.Spec()["values"].(spec)
		allowed, ok := values["credentials"].([]any)
		if !ok {
			return errors.New("check Package/dns values.credentials")
		}
		fmt.Fprintln(w.out, "Credentials allowed by Package/dns:", allowed)
		credential, err := dnsCredential(w, provider)
		if err != nil {
			return err
		}
		if !slices.Contains(allowed, any(credential)) {
			if !w.yes("Allow Package/dns to use Credential/"+credential+"?", true) {
				return errors.New("Domain requires access to the selected Credential")
			}
			if err := w.Patch(key, spec{"values": spec{"credentials": append(allowed, credential)}}); err != nil {
				return err
			}
			w.created = append(w.created, key)
		}
		if err := w.add(id("dns", "Domain", name), spec{"provider": provider, "credentials": credential}); err != nil {
			return err
		}
	case "binding":
		name := w.ask("Binding identifier", "")
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return errors.New("invalid binding identifier")
		}
		fields := spec{"name": names.Canonical(w.ask("Fully qualified DNS name", ""))}
		target := strings.ToUpper(w.ask("Edge or record type (A, AAAA, TXT, CNAME, MX, NS, SRV)", "edge"))
		switch target {
		case "EDGE":
			fields["edge"] = w.ask("Edge name", "")
		case "A", "AAAA", "TXT", "CNAME", "MX", "NS", "SRV":
			value := w.ask("Record value", "")
			if value == "" {
				return errors.New("missing value")
			}
			fields["record"] = spec{"type": target, "value": value}
		default:
			return errors.New("unknown DNS target")
		}
		if err := w.add(id("dns", "DNSBinding", name), fields); err != nil {
			return err
		}
	default:
		return errors.New("expected domain or binding")
	}
	return doctorDNS(w)
}

func doctorDNS(w *wizard) error {
	all, err := w.List()
	if err != nil {
		return err
	}
	pkg, err := w.Get(id("packages", "Package", "dns"))
	if err != nil && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	var allowed []any
	if pkg != nil {
		values, _ := pkg.Spec()["values"].(spec)
		allowed, _ = values["credentials"].([]any)
		if pkg.Spec()["chart"] != "dns" || len(allowed) == 0 {
			return errors.New("check Package/dns chart and values.credentials")
		}
		for _, item := range allowed {
			name, _ := item.(string)
			if _, err := w.Get(id("credentials", "Credential", name)); err != nil {
				return fmt.Errorf("check Credential/%s: %w", name, err)
			}
		}
	}
	zones := map[string]bool{}
	for _, r := range all {
		if r.ID() != id("dns", "Domain", r.ID().Name) {
			continue
		}
		credential, _ := r.Spec()["credentials"].(string)
		if !slices.Contains(allowed, any(credential)) {
			return fmt.Errorf("allow Credential/%s in Package/dns", credential)
		}
		zones[r.ID().Name] = true
	}
	for _, r := range all {
		if r.ID() != id("dns", "DNSBinding", r.ID().Name) {
			continue
		}
		host, _ := r.Spec()["name"].(string)
		if names.Domain(host, zones) == "" {
			return fmt.Errorf("no Domain for %s", host)
		}
		if edge, ok := r.Spec()["edge"].(string); ok {
			if _, err := w.Get(id("edge", "Edge", edge)); err != nil {
				return fmt.Errorf("check Edge/%s: %w", edge, err)
			}
		}
	}
	return nil
}
