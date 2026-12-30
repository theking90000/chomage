package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

func addGitWatch(w *wizard) error {
	key := id("packages", "Package", "git-watch")
	pkg, err := w.Get(key)
	w.stem = "git-watch"
	if errors.Is(err, editor.ErrNotFound) {
		fields, err := w.chart("git-watch")
		if err != nil {
			return err
		}
		fmt.Fprintln(w.out, "Once the CRD is installed, run chomage add git-watch again to configure the webhook and its Credential.")
		return w.add(key, fields)
	}
	if err != nil {
		return err
	}
	if pkg.Spec()["chart"] != "git-watch" {
		return errors.New("unexpected Package/git-watch chart")
	}
	sync := w.ask("GitSync name", "")
	name := w.ask("GitWatch name", sync)
	if w.err != nil {
		return w.err
	}
	key = id("git", "GitWatch", name)
	if existing, err := w.Get(key); err == nil {
		fields := existing.Spec()
		if fields["gitSync"] != sync {
			return fmt.Errorf("GitWatch/%s already targets another GitSync", name)
		}
		if err := checkGitWatch(w, name, fields); err != nil {
			return err
		}
		return w.offerWebhook(name, fields)
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	provider := w.ask("Provider (github or gitlab)", "github")
	credential := w.ask("Webhook Credential (created if missing)", name+"-webhook")
	edge := w.ask("Edge name", "internet")
	domain := w.ask("Dedicated webhook domain", "")
	path := w.ask("Public path", "/git/"+strings.ReplaceAll(name, ".", "-"))
	if w.err != nil {
		return w.err
	}
	fields := spec{"gitSync": sync, "provider": provider, "credentials": credential, "ingress": spec{"edge": edge, "domain": domain, "path": path}}
	if err := validateGitWatch(w, name, fields); err != nil {
		return err
	}
	if _, err := w.Get(id("credentials", "Credential", credential)); errors.Is(err, editor.ErrNotFound) {
		if err := w.createWebhookCredential(credential, w.webhookRepo(fields) != ""); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := w.add(key, fields); err != nil {
		return err
	}
	w.watchName = name
	fmt.Fprintf(w.out, "Webhook URL: https://%s%s\n", domain, path)
	return nil
}

func (w *wizard) createWebhookCredential(name string, generate bool) error {
	cluster, err := w.cluster()
	if err != nil {
		return err
	}
	if cluster == "" {
		return errors.New("creating a webhook Credential requires a Cluster and its operator key")
	}
	if !w.yes("Create Credential/"+name+" and share it with the "+cluster+" operator?", true) {
		return errors.New("select an existing operator-shared webhook Credential")
	}
	beside := w.beside
	if w.personal == nil {
		if err := w.unlock(); err != nil {
			return err
		}
		w.beside = beside
	}
	if err := w.loadOperatorKey(cluster); err != nil {
		return err
	}
	prompt := "Paste a dedicated webhook secret from your password manager"
	if generate {
		prompt += " (Enter to generate for gh)"
	}
	secret := w.read(prompt, true)
	if w.err != nil {
		return w.err
	}
	if secret == "" && generate {
		secret = rand.Text()
	}
	if strings.TrimSpace(secret) == "" {
		return errors.New("a webhook secret is required for manual registration")
	}
	return w.credential(name, []byte(secret), w.shared()...)
}

func checkGitWatch(w *wizard, name string, fields spec) error {
	if err := validateGitWatch(w, name, fields); err != nil {
		return err
	}
	if _, err := w.Get(id("credentials", "Credential", fields["credentials"].(string))); err != nil {
		return fmt.Errorf("check Credential/%s: %w", fields["credentials"], err)
	}
	return nil
}

func validateGitWatch(w *wizard, name string, fields spec) error {
	ingress, _ := fields["ingress"].(spec)
	for _, v := range []any{name, fields["gitSync"], fields["credentials"], ingress["domain"], ingress["edge"]} {
		s, _ := v.(string)
		if len(validation.IsDNS1123Subdomain(s)) != 0 {
			return errors.New("invalid GitWatch name, reference or domain")
		}
	}
	if fields["provider"] != "github" && fields["provider"] != "gitlab" {
		return errors.New("expected github or gitlab")
	}
	if path, ok := ingress["path"]; ok {
		s, _ := path.(string)
		if len(s) > 1024 || !regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)+$`).MatchString(s) {
			return errors.New("invalid webhook path")
		}
	}
	sync, err := w.Get(id("git", "GitSync", fields["gitSync"].(string)))
	if err != nil {
		return fmt.Errorf("check GitSync/%s: %w", fields["gitSync"], err)
	}
	if sync.Spec()["credentials"] == fields["credentials"] {
		return errors.New("use a separate webhook Credential")
	}
	return nil
}

func doctorGitWatch(w *wizard) error {
	all, err := w.List()
	if err != nil {
		return err
	}
	pkg, err := w.Get(id("packages", "Package", "git-watch"))
	if err != nil && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if pkg != nil && pkg.Spec()["chart"] != "git-watch" {
		return errors.New("unexpected Package/git-watch chart")
	}
	for _, r := range all {
		if r.ID() != id("git", "GitWatch", r.ID().Name) {
			continue
		}
		if pkg == nil {
			return errors.New("missing Package/git-watch")
		}
		if err := checkGitWatch(w, r.ID().Name, r.Spec()); err != nil {
			return fmt.Errorf("GitWatch/%s: %w", r.ID().Name, err)
		}
	}
	return nil
}
