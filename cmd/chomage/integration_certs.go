package main

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"

	"github.com/theking90000/chomage/applications/certs/request"
	"github.com/theking90000/chomage/packages/git/editor"
)

func addCerts(w *wizard) error {
	key := id("packages", "Package", "certs")
	if _, err := w.Get(key); err == nil {
		return errors.New("Package/certs already exists. Declare a namespaced Certificate in YAML")
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = "certs"
	fields, err := w.chart("certs")
	if err != nil {
		return err
	}
	values := spec{"email": w.ask("ACME account email", "")}
	if server := strings.TrimSpace(w.read("ACME directory URL (empty for Let's Encrypt production)", false)); server != "" {
		values["server"] = server
	}
	if w.err != nil {
		return w.err
	}
	if err := checkAccount(values); err != nil {
		return err
	}
	fields["values"] = values
	fmt.Fprintln(w.out, "Install cert-manager and DNS before syncing. Declare Certificates in YAML with an explicit namespace.")
	return w.add(key, fields)
}

func checkAccount(values spec) error {
	email, _ := values["email"].(string)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return errors.New("invalid ACME account email")
	}
	if raw, ok := values["server"]; ok {
		server, _ := raw.(string)
		u, err := url.Parse(server)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return errors.New("expected HTTPS ACME directory URL")
		}
	}
	return nil
}

func doctorCerts(w *wizard) error {
	list, err := w.List()
	if err != nil {
		return err
	}
	zones := map[string]bool{}
	installed := false
	targets := map[string]string{}
	for _, r := range list {
		if r.ID().APIVersion == "cert-manager.io/v1" && r.ID().Kind == "Certificate" {
			meta, _ := r["metadata"].(spec)
			ns, _ := meta["namespace"].(string)
			secret, _ := r.Spec()["secretName"].(string)
			targets[ns+"/"+secret] = r.ID().Name
		}
		switch r.ID() {
		case id("packages", "Package", "certs"):
			if r.Spec()["chart"] != "certs" {
				return errors.New("unexpected Package/certs chart")
			}
			values, _ := r.Spec()["values"].(spec)
			if err := checkAccount(values); err != nil {
				return err
			}
			installed = true
		case id("dns", "Domain", r.ID().Name):
			zones[r.ID().Name] = true
		}
	}
	for _, r := range list {
		if r.ID() != id("certs", "Certificate", r.ID().Name) {
			continue
		}
		if !installed {
			return errors.New("missing Package/certs")
		}
		meta, _ := r["metadata"].(spec)
		ns, _ := meta["namespace"].(string)
		if ns == "" {
			return fmt.Errorf("Certificate/%s needs a namespace", r.ID().Name)
		}
		secret, _ := r.Spec()["secretName"].(string)
		target := ns + "/" + secret
		if other, found := targets[target]; found {
			return fmt.Errorf("Certificate/%s: SecretConflict: Secret %s also targeted by Certificate/%s", r.ID().Name, target, other)
		}
		targets[target] = r.ID().Name
		var hosts []string
		values, _ := r.Spec()["dnsNames"].([]any)
		for _, v := range values {
			host, _ := v.(string)
			hosts = append(hosts, host)
		}
		if _, reason := request.Zone(secret, hosts, zones); reason != "" {
			return fmt.Errorf("Certificate/%s: %s", r.ID().Name, reason)
		}
	}
	return nil
}
