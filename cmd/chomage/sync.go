package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/theking90000/chomage/packages/git/editor"
)

// Only public material survives the local review.
type syncPlan struct {
	url, branch, title, public string
	create, writer             bool
}

// Existing installations may still pin the original chart.
func isOperatorChart(chart any) bool {
	return chart == operatorChart || chart == "chomage-operator"
}

func (w *wizard) operator(sync bool) error {
	name, err := w.cluster()
	if err != nil {
		return err
	}
	if name == "" {
		return errors.New("run chomage init first")
	}
	pkg := id("packages", "Package", "chomage-operator")
	items, err := w.List()
	if err != nil {
		return err
	}
	for _, item := range items {
		k := item.ID()
		customOperator := k == id("packages", "Package", k.Name) && isOperatorChart(item.Spec()["chart"]) && k != pkg
		customSync := k == id("git", "GitSync", k.Name) && k.Name != name+"-sync"
		if k == id("operator", "Operator", k.Name) || customOperator || customSync {
			return fmt.Errorf("custom %s/%s already configured, review it manually", k.Kind, k.Name)
		}
	}
	if err := w.loadOperatorKey(name); err != nil {
		return err
	}
	r, err := w.Get(pkg)
	if errors.Is(err, editor.ErrNotFound) {
		return w.addOperator(name, sync)
	}
	if err != nil {
		return err
	}
	if !isOperatorChart(r.Spec()["chart"]) || operatorIdentity(r.Spec()) != name+"-operator" {
		return errors.New("unexpected chart or identity in Package/chomage-operator")
	}
	_, err = w.Get(id("git", "GitSync", name+"-sync"))
	if err == nil {
		return w.loadSync(name, r.Spec())
	}
	if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if !sync && !w.yes("Operator already configured. Add Git synchronization?", false) {
		fmt.Fprintln(w.out, "✓ Operator already configured.")
		return w.err
	}
	w.beside = &pkg
	return w.newSync(name)
}

func operatorIdentity(fields spec) string {
	values, _ := fields["values"].(spec)
	identity, _ := values["identity"].(spec)
	name, _ := identity["credential"].(string)
	return name
}

func (w *wizard) loadSync(name string, fields spec) error {
	r, err := w.Get(id("git", "GitSync", name+"-sync"))
	if err != nil {
		return err
	}
	s := r.Spec()
	if operatorIdentity(fields) != name+"-operator" || s["credentials"] != name+"-deploy" {
		return errors.New("custom GitSync credentials, review manually")
	}
	remote, _ := s["url"].(string)
	branch, _ := s["branch"].(string)
	normalized, err := sshURL(remote)
	if err != nil || !strings.HasPrefix(remote, "ssh://") || !validBranch(branch) {
		return errors.New("check GitSync SSH URL and branch")
	}
	if err := w.loadOperatorKey(name); err != nil {
		return err
	}
	payload, err := w.sshCredential(name + "-deploy")
	if err != nil {
		return err
	}
	if err := verifyHost(normalized, []byte(payload["known_hosts"])); err != nil {
		return err
	}
	return w.plan(normalized, branch, name, []byte(payload["identity"]), false)
}

func (w *wizard) sshCredential(name string) (map[string]string, error) {
	data, err := w.decrypt(name, w.op)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	var payload map[string]string
	if yaml.Load(data, &payload) != nil || payload["known_hosts"] == "" {
		return nil, fmt.Errorf("invalid SSH Credential/%s", name)
	}
	return payload, nil
}

func (w *wizard) plan(remote, branch, name string, key []byte, create bool) error {
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return errors.New("cannot read SSH deploy key")
	}
	w.syncPlan = &syncPlan{url: remote, branch: branch, title: "chomage-" + name + "-deploy", public: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), create: create}
	return nil
}

func (w *wizard) newSync(name string) error {
	if _, err := w.Get(id("git", "GitSync", name+"-sync")); !errors.Is(err, editor.ErrNotFound) {
		return errors.New("cannot add GitSync, check existing declarations")
	}
	remote, create, err := w.repository(name)
	if err != nil {
		return err
	}
	branch := w.ask("Branch", currentBranch())
	if !validBranch(branch) {
		return errors.New("invalid branch name")
	}
	instructions := "Register this public key as a read-only deploy key on the Git repository."
	if w.tty != nil {
		instructions = ""
	}
	key, err := w.sshKey("SSH deploy", "chomage-"+name+"-deploy", instructions)
	if err != nil {
		return err
	}
	defer clear(key)
	if err = w.plan(remote, branch, name, key, create); err != nil {
		return err
	}
	hosts, err := w.hostKeys(remote)
	if err != nil {
		return err
	}
	data, err := yaml.Dump(spec{"identity": string(key), "known_hosts": string(hosts)})
	if err != nil {
		return err
	}
	defer clear(data)
	if err = w.credential(name+"-deploy", data, w.op.Recipient()); err != nil {
		return err
	}
	return w.add(id("git", "GitSync", name+"-sync"), spec{"url": remote, "branch": branch, "interval": "5m", "credentials": name + "-deploy"})
}

func hostName(remote string) string {
	u, _ := url.Parse(remote)
	port := u.Port()
	if port == "" {
		port = "22"
	}
	return knownhosts.Normalize(net.JoinHostPort(u.Hostname(), port))
}

func (w *wizard) hostKeys(remote string) ([]byte, error) {
	host := hostName(remote)
	if home, err := os.UserHomeDir(); err == nil && w.tty != nil {
		out, err := exec.Command("ssh-keygen", "-F", host, "-f", filepath.Join(home, ".ssh", "known_hosts")).Output()
		if err == nil {
			var matches strings.Builder
			for _, line := range strings.Split(string(out), "\n") {
				if strings.HasPrefix(line, "#") || line == "" {
					continue
				}
				marker, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line))
				if err != nil || marker != "" {
					return nil, errors.New("review marked or invalid known_hosts entries for " + host)
				}
				fmt.Fprintf(&matches, "%s %s", host, ssh.MarshalAuthorizedKey(key))
			}
			if matches.Len() > 0 && w.yes("Use trusted ~/.ssh/known_hosts entries for "+host+"?", true) {
				return []byte(matches.String()), nil
			}
		}
	}
	data, err := w.file("Verified known_hosts file for " + host)
	if err != nil {
		return nil, err
	}
	return data, verifyHost(remote, data)
}

// Ask OpenSSH to match hashed hostnames and nonstandard ports without writing
// decrypted material to disk. Plain entries also work without ssh-keygen.
func verifyHost(remote string, data []byte) error {
	host := hostName(remote)
	path, lookupErr := exec.LookPath("ssh-keygen")
	if lookupErr == nil {
		cmd := exec.Command(path, "-F", host, "-f", "/dev/stdin")
		cmd.Stdin = bytes.NewReader(data)
		var err error
		data, err = cmd.Output()
		if err != nil {
			return errors.New("expected a verified known_hosts entry for " + host)
		}
	}
	return matchHost(host, data, lookupErr == nil)
}

func matchHost(host string, data []byte, filtered bool) error {
	matched := false
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		marker, hosts, _, _, _, err := ssh.ParseKnownHosts([]byte(line))
		if err != nil || marker != "" {
			return errors.New("review marked or invalid known_hosts entries for " + host)
		}
		if slices.Contains(hosts, host) || filtered {
			matched = true
		}
	}
	if !matched {
		return errors.New("expected a verified known_hosts entry for " + host)
	}
	return nil
}
