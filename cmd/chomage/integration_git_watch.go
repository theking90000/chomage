package main

import (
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
		fmt.Fprintln(w.out, "Once the CRD is installed, run chomage add git-watch again with a dedicated operator-shared webhook Credential.")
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
	provider := w.ask("Provider (github or gitlab)", "github")
	credential := w.ask("Operator-shared webhook Credential", name+"-webhook")
	edge := w.ask("Edge name", "internet")
	domain := w.ask("Dedicated webhook domain", "")
	path := strings.TrimSpace(w.read("Public path (leave empty for the generated Flux path)", false))
	if w.err != nil {
		return w.err
	}
	ingress := spec{"edge": edge, "domain": domain}
	if path != "" {
		ingress["path"] = path
	}
	fields := spec{"gitSync": sync, "provider": provider, "credentials": credential, "ingress": ingress}
	if err := checkGitWatch(w, name, fields); err != nil {
		return err
	}
	fmt.Fprintf(w.out, "When GitWatch is ready, register GitWatch/%s status.url for push events using the secret in Credential/%s.\n", name, credential)
	return w.add(id("git", "GitWatch", name), fields)
}

func checkGitWatch(w *wizard, name string, fields spec) error {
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
	if _, err := w.Get(id("credentials", "Credential", fields["credentials"].(string))); err != nil {
		return fmt.Errorf("check Credential/%s: %w", fields["credentials"], err)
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
