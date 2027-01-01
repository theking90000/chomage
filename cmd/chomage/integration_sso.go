package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

func addSSO(w *wizard) error {
	key := id("packages", "Package", "sso")
	if _, err := w.Get(key); err == nil {
		return errors.New("Package/sso already exists. Declare OIDCClient, SSOGroup and SSOUser resources in YAML")
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = "sso"
	pkg, err := w.chart("sso")
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, "Pocket ID can adopt an existing account by username or email. Verify both before granting admin rights.")
	edge := w.ask("Edge name", "internet")
	domain := w.ask("Dedicated HTTPS domain for Pocket ID", "")
	username := w.ask("Pocket ID administrator username", "")
	email := w.ask("Pocket ID administrator email", "")
	class := w.ask("SQLite StorageClass name", "")
	pvc := strings.TrimSpace(w.read("PVC name (empty for pocket-id-data)", false))
	name := w.ask("Encryption key Credential name", "pocket-id-encryption")
	if w.err != nil {
		return w.err
	}
	values := spec{
		"admin":            spec{"username": username, "email": email},
		"storageClassName": class,
		"credentialsRef":   spec{"name": name},
		"ingress":          spec{"edge": edge, "domain": domain},
	}
	if pvc != "" {
		values["pvcName"] = pvc
	}
	if err := validateSSO(values); err != nil {
		return err
	}
	if _, err := w.Get(id("credentials", "Credential", name)); errors.Is(err, editor.ErrNotFound) {
		if err := generateSSOKey(w, name); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	pkg["values"] = values
	fmt.Fprintf(w.out, "After HTTPS is ready at https://%s, retrieve the one-time link from Secret chomage-system/bootstrap-admin-login-code. Back up the Credential and SQLite volume together.\n", domain)
	return w.add(key, pkg)
}

func generateSSOKey(w *wizard, name string) error {
	cluster, err := w.cluster()
	if err != nil {
		return err
	}
	if cluster == "" || !w.yes("Generate Credential/"+name+" and share it with the "+cluster+" operator?", true) {
		return errors.New("provide an existing operator-shared encryption Credential")
	}
	if w.personal == nil {
		beside := w.beside
		if err := w.unlock(); err != nil {
			return err
		}
		w.beside = beside
	}
	if err := w.loadOperatorKey(cluster); err != nil {
		return err
	}
	var key [32]byte
	rand.Read(key[:])
	return w.credential(name, []byte(base64.StdEncoding.EncodeToString(key[:])), w.shared()...)
}

func validateSSO(values spec) error {
	admin, _ := values["admin"].(spec)
	username, _ := admin["username"].(string)
	email, _ := admin["email"].(string)
	if len(username) > 50 || !regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9_.@-]*[a-zA-Z0-9])?$`).MatchString(username) {
		return errors.New("Package/sso: invalid admin.username")
	}
	if address, err := mail.ParseAddress(email); err != nil || address.Address != email {
		return errors.New("Package/sso: invalid admin.email")
	}
	ingress, _ := values["ingress"].(spec)
	ref, _ := values["credentialsRef"].(spec)
	checks := map[string]any{
		"storageClassName":    values["storageClassName"],
		"credentialsRef.name": ref["name"],
		"ingress.domain":      ingress["domain"],
		"pvcName":             values["pvcName"],
	}
	if edge, ok := ingress["edge"]; ok {
		checks["ingress.edge"] = edge
	}
	for field, value := range checks {
		if field == "pvcName" && (value == nil || value == "") {
			continue
		}
		s, _ := value.(string)
		if len(validation.IsDNS1123Subdomain(s)) != 0 {
			return fmt.Errorf("Package/sso: invalid %s", field)
		}
	}
	return nil
}

func doctorSSO(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", "sso"))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if pkg.Spec()["chart"] != "sso" {
		return errors.New("unexpected Package/sso chart")
	}
	values, _ := pkg.Spec()["values"].(spec)
	if err := validateSSO(values); err != nil {
		return err
	}
	name := values["credentialsRef"].(spec)["name"].(string)
	if _, err := w.Get(id("credentials", "Credential", name)); err != nil {
		return fmt.Errorf("Package/sso: check Credential/%s: %w", name, err)
	}
	return nil
}
