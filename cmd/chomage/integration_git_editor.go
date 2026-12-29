package main

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v4"

	"github.com/theking90000/chomage/packages/git/editor"
)

const editorChart = "git-editor"

func addGitEditor(w *wizard) error    { return w.gitEditor(true) }
func doctorGitEditor(w *wizard) error { return w.gitEditor(false) }

func (w *wizard) gitEditor(add bool) error {
	pkg := id("packages", "Package", editorChart)
	existing, err := w.Get(pkg)
	installed := err == nil
	if !installed && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if !installed && !add {
		return nil
	}

	name, err := w.cluster()
	if err != nil {
		return err
	}
	op := id("packages", "Package", "chomage-operator")
	operator, err := w.Get(op)
	if err != nil || !isOperatorChart(operator.Spec()["chart"]) || operatorIdentity(operator.Spec()) != name+"-operator" {
		return errors.New("check Package/chomage-operator with chomage add operator")
	}
	syncName := name + "-sync"
	sync, err := w.Get(id("git", "GitSync", syncName))
	if err != nil {
		return fmt.Errorf("run chomage git sync first: %w", err)
	}
	writer := name + "-write"
	if installed {
		values, _ := existing.Spec()["values"].(spec)
		writer, _ = values["credential"].(string)
		if existing.Spec()["chart"] != editorChart || values["gitSync"] != syncName || writer == "" {
			return errors.New("unexpected Package/git-editor chart or values, review manually")
		}
	}
	if writer == sync.Spec()["credentials"] {
		return errors.New("Git Editor requires a separate writer credential")
	}
	fmt.Fprintln(w.out, "! Git Editor has no caller authentication. Restrict network access to trusted clients. Anyone who can reach it can publish changes.")
	if !add {
		if _, err := w.Get(id("credentials", "Credential", writer)); err != nil {
			return fmt.Errorf("check Credential/%s: %w", writer, err)
		}
		fmt.Fprintf(w.out, "✓ Git Editor references GitSync/%s and Credential/%s\n", syncName, writer)
		if w.tty == nil || !w.yes("Verify the Git Editor writer with unlocked credentials?", false) {
			return nil
		}
		if w.personal == nil {
			if err := w.unlock(); err != nil {
				return err
			}
		}
	}
	if err := w.loadSync(name, operator.Spec()); err != nil {
		return fmt.Errorf("check chomage git sync: %w", err)
	}
	var fields spec
	create := false
	if !installed {
		w.beside = &op
		fields, err = w.chart(editorChart)
		if err != nil {
			return err
		}
		create = w.yes("Create a dedicated Git Editor credential?", true)
		if !create {
			writer = w.ask("Existing writer credential", writer)
		}
	}
	if err := w.editorWriter(name, writer, create); err != nil {
		return err
	}
	if !add {
		return w.checkWriter()
	}
	if installed {
		return nil
	}
	fields["values"] = spec{"gitSync": syncName, "credential": writer}
	return w.add(pkg, fields)
}

func (w *wizard) checkWriter() error {
	fmt.Fprintln(w.out, "✓ Independent writer key and SSH host entry verified")
	if repo := githubRepo(w.syncPlan.url); repo != "" && w.githubLogin() != "" {
		found, err := keyStatus(repo, w.syncPlan)
		if err != nil {
			return err
		}
		if !found {
			return errors.New("writer key missing on GitHub, rerun chomage add git-editor")
		}
		fmt.Fprintln(w.out, "✓ GitHub writer key verified")
	}
	return nil
}

func (w *wizard) editorWriter(name, writer string, create bool) error {
	reader := w.syncPlan
	if writer == "" || writer == name+"-deploy" {
		return errors.New("expected a separate writer credential")
	}
	payload, err := w.sshCredential(writer)
	if create && err == nil {
		return fmt.Errorf("Credential/%s already exists, choose an existing credential to reuse it", writer)
	}
	if create && errors.Is(err, editor.ErrNotFound) {
		deploy, err := w.sshCredential(name + "-deploy")
		if err != nil {
			return err
		}
		key, err := w.sshKey("Git Editor writer", "chomage-"+writer, "")
		if err != nil {
			return err
		}
		defer clear(key)
		payload = map[string]string{"identity": string(key), "known_hosts": deploy["known_hosts"]}
	} else if err != nil {
		return err
	}
	if err := matchHost(hostName(reader.url), []byte(payload["known_hosts"]), false); err != nil {
		return fmt.Errorf("Git Editor requires plain known_hosts entries: %w", err)
	}
	if err := w.plan(reader.url, reader.branch, name, []byte(payload["identity"]), false); err != nil {
		return err
	}
	if reader.public == w.syncPlan.public {
		return errors.New("Git Editor cannot reuse the GitSync key")
	}
	if create {
		data, err := yaml.Dump(payload)
		if err != nil {
			return err
		}
		defer clear(data)
		if err = w.credential(writer, data, w.op.Recipient()); err != nil {
			return err
		}
	}
	w.syncPlan.writer = true
	w.syncPlan.title = "chomage-" + writer
	return nil
}
