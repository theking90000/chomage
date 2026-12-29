package main

import (
	"errors"
	"fmt"
	"strings"

	"filippo.io/age"

	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/git/editor"
)

func (w *wizard) createOperatorKey(name string) error {
	op, err := age.GenerateHybridIdentity()
	if err != nil {
		return err
	}
	raw := []byte(op.String())
	defer clear(raw)
	if err := w.credential(name+"-operator", raw, w.personal.Recipient()); err != nil {
		return err
	}
	w.op = op
	return nil
}

func (w *wizard) loadOperatorKey(name string) error {
	if w.op != nil {
		return nil
	}
	raw, err := w.decrypt(name+"-operator", w.personal)
	if err != nil {
		if errors.Is(err, editor.ErrNotFound) {
			return fmt.Errorf("missing Credential/%s-operator, check the cluster identity with chomage operator add", name)
		}
		return fmt.Errorf("unlock Credential/%s-operator: %w", name, err)
	}
	defer clear(raw)
	op, err := age.ParseHybridIdentity(string(raw))
	if err != nil || op.Recipient().String() == w.personal.Recipient().String() {
		return errors.New("invalid or non-independent operator identity")
	}
	w.op = op
	return nil
}

// An existing reference must resolve. Never replace a lost or custom identity.
func (w *wizard) prepareOperator(name string, fields spec) error {
	values, ok := fields["values"].(spec)
	if _, exists := fields["values"]; exists && !ok {
		return errors.New("custom operator values, review manually")
	}
	_, bound := values["identity"]
	if bound && operatorIdentity(fields) != name+"-operator" {
		return errors.New("custom operator identity, review manually")
	}
	_, err := w.Get(id("credentials", "Credential", name+"-operator"))
	if errors.Is(err, editor.ErrNotFound) && bound {
		return fmt.Errorf("restore missing Credential/%s-operator before continuing", name)
	}
	if errors.Is(err, editor.ErrNotFound) {
		cluster := id("", "Cluster", name)
		w.beside = &cluster
		if err := w.createOperatorKey(name); err != nil {
			return err
		}
	} else if err := w.loadOperatorKey(name); err != nil {
		return err
	}
	if fields != nil && !bound {
		pkg := id("packages", "Package", "chomage-operator")
		if err := w.Patch(pkg, spec{"values": spec{"identity": spec{"credential": name + "-operator"}}}); err != nil {
			return err
		}
		w.created = append(w.created, pkg)
	}
	return w.shareExisting(name)
}

// Each hybrid recipient written by the wizard has one stanza. Refuse to
// replace envelopes containing any additional recipients.
type soleRecipient struct{ age.Identity }

func (s soleRecipient) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	if len(stanzas) != 1 {
		return nil, age.ErrIncorrectIdentity
	}
	return s.Identity.Unwrap(stanzas)
}

func (w *wizard) delegationCandidates(cluster string) ([]string, error) {
	items, err := w.List()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, r := range items {
		k, fields := r.ID(), r.Spec()
		switch k {
		case id("", "Cluster", cluster):
			if fields["secret"] == cluster+"-secret" {
				names = append(names, cluster+"-secret")
			}
			if fields["trustdToken"] == cluster+"-trust" {
				names = append(names, cluster+"-trust")
			}
		case id("networking", "NetworkMember", k.Name):
			if fields["network"] == cluster+"-net" && fields["key"] == k.Name+"-wireguard" {
				names = append(names, k.Name+"-wireguard")
			}
		case id("talos", "TalosEnrollment", k.Name):
			if fields["machine"] != k.Name {
				continue
			}
			role, _ := fields["configuration"].(string)
			cfg, err := w.Get(id("talos", "TalosConfiguration", role))
			if err != nil || cfg.Spec()["cluster"] != cluster {
				continue
			}
			m, err := w.Get(id("", "Machine", k.Name))
			if err != nil {
				continue
			}
			provision, _ := m.Spec()["provisioning"].(spec)
			ssh, _ := provision["ssh"].(spec)
			if ssh["key"] == k.Name+"-ssh" {
				names = append(names, k.Name+"-ssh")
			}
		}
	}
	return names, nil
}

func (w *wizard) shareExisting(cluster string) error {
	names, err := w.delegationCandidates(cluster)
	if err != nil {
		return err
	}
	var pending []string
	for _, name := range names {
		raw, err := w.decrypt(name, w.op)
		clear(raw)
		if err == nil {
			continue
		}
		if !errors.Is(err, cryptography.ErrNoMatchingIdentity) {
			return fmt.Errorf("inspect Credential/%s: %w", name, err)
		}
		raw, err = w.decrypt(name, soleRecipient{w.personal})
		clear(raw)
		if errors.Is(err, cryptography.ErrNoMatchingIdentity) {
			fmt.Fprintf(w.out, "Leaving Credential/%s unchanged: other recipients, review manually.\n", name)
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect Credential/%s: %w", name, err)
		}
		pending = append(pending, name)
	}
	if len(pending) == 0 || !w.yes("Share existing credentials with the cluster operator ("+strings.Join(pending, ", ")+")?", false) {
		return w.err
	}
	for _, name := range pending {
		raw, err := w.decrypt(name, soleRecipient{w.personal})
		if err != nil {
			return err
		}
		fields, err := encrypted(raw, w.shared()...)
		clear(raw)
		if err != nil {
			return err
		}
		key := id("credentials", "Credential", name)
		if err := w.Patch(key, fields); err != nil {
			return err
		}
		w.created = append(w.created, key)
	}
	return nil
}
