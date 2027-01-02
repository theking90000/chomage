package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
	"golang.org/x/term"

	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/git/editor"
)

type spec = map[string]any

type wizard struct {
	*editor.Session
	stem      string
	beside    *editor.ID
	in        *bufio.Reader
	out       io.Writer
	tty       *os.File
	err       error // Stop prompting after an interrupted read.
	personal  *age.HybridIdentity
	op        *age.HybridIdentity
	syncPlan  *syncPlan
	watchName string
	changed   []editor.ID
	updates   map[editor.ID]string

	newRecipient func(string) (*age.ScryptRecipient, error)
}

func (w *wizard) section(title string) {
	if w.err != nil {
		return
	}
	if f, ok := w.out.(*os.File); ok && term.IsTerminal(int(f.Fd())) && os.Getenv("NO_COLOR") == "" {
		title = "\033[1;36m" + title + "\033[0m"
	}
	fmt.Fprintf(w.out, "\n  ◆  %s\n\n", title)
}

func (w *wizard) read(label string, secret bool) string {
	if w.err != nil {
		return ""
	}
	fmt.Fprintf(w.out, "  │  %s › ", label)
	if secret && w.tty != nil {
		var line []byte
		line, w.err = term.ReadPassword(int(w.tty.Fd()))
		fmt.Fprintln(w.out)
		return string(line)
	}
	var line string
	line, w.err = w.in.ReadString('\n')
	return strings.TrimRight(line, "\r\n")
}

func (w *wizard) ask(label, def string) string {
	if def != "" {
		label += " [" + def + "]"
	}
	for w.err == nil {
		s := strings.TrimSpace(w.read(label, false))
		if s != "" {
			return s
		}
		if def != "" {
			return def
		}
		fmt.Fprintln(w.out, "  │  Enter a value to continue.")
	}
	return ""
}

func (w *wizard) yes(label string, def bool) bool {
	hint := " [y/N]"
	if def {
		hint = " [Y/n]"
	}
	for w.err == nil {
		switch strings.ToLower(strings.TrimSpace(w.read(label+hint, false))) {
		case "":
			return def && w.err == nil
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
	}
	return false
}

func (w *wizard) file(label string) ([]byte, error) {
	path := w.ask(label, "")
	if w.err != nil {
		return nil, w.err
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(home, path[2:])
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 128<<10+1))
	if err != nil || len(data) == 0 || len(data) > 128<<10 {
		return nil, errors.New("expected a nonempty file up to 128 KiB")
	}
	return data, nil
}

func id(group, kind, name string) editor.ID {
	if group != "" {
		group += "."
	}
	return editor.ID{APIVersion: group + "chomage.dev/v1", Kind: kind, Name: name}
}

func (w *wizard) add(key editor.ID, fields spec) error {
	if w.err != nil {
		return w.err
	}
	var err error
	if w.beside == nil {
		err = w.CreateFile(key, fields, w.stem)
	} else {
		err = w.Create(key, fields, w.beside)
	}
	if err != nil {
		return fmt.Errorf("%s/%s: %w", key.Kind, key.Name, err)
	}
	w.beside = &key
	w.changed = append(w.changed, key)
	if key == id("packages", "Package", key.Name) && key.Name != updaterChart {
		return w.offerPolicy(key)
	}
	return nil
}

func (w *wizard) identity() error {
	w.stem = "identities"
	items, err := w.List()
	if err != nil {
		return err
	}
	for _, r := range items {
		key := r.ID()
		if key == id("credentials", "Identity", key.Name) {
			w.beside = &key
			break
		}
	}
	name := w.ask("Identity name", "personal")
	password := w.read("New passphrase", true)
	if password == "" || password != w.read("Repeat passphrase", true) {
		return errors.New("passphrases must match and be nonempty")
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return err
	}
	recipient := w.newRecipient
	if recipient == nil {
		recipient = age.NewScryptRecipient
	}
	lock, err := recipient(password)
	if err != nil {
		return err
	}
	data, err := cryptography.Encrypt([]byte(key.String()), lock)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	writer := armor.NewWriter(&buf)
	if _, err = writer.Write(data); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	w.personal = key
	return w.add(id("credentials", "Identity", name), spec{"encryptionMode": "passphrase", "identity": buf.String()})
}

func (w *wizard) unlock() error {
	items, err := w.List()
	if err != nil {
		return err
	}
	var names []string
	for _, r := range items {
		if r.ID() == id("credentials", "Identity", r.ID().Name) {
			names = append(names, r.ID().Name)
		}
	}
	if len(names) == 0 {
		return errors.New("run chomage identity create first")
	}
	name := names[0]
	if len(names) > 1 {
		name = w.ask("Identity ("+strings.Join(names, ", ")+")", name)
	}
	r, err := w.Get(id("credentials", "Identity", name))
	if err != nil {
		return err
	}
	keyID := r.ID()
	w.beside = &keyID
	data, _ := r.Spec()["identity"].(string)
	if r.Spec()["encryptionMode"] != "passphrase" {
		return errors.New("select a passphrase-protected identity")
	}
	sealed, err := io.ReadAll(armor.NewReader(strings.NewReader(data)))
	if err != nil {
		return errors.New("invalid armored identity")
	}
	lock, err := age.NewScryptIdentity(w.read("Passphrase for "+name, true))
	if err != nil {
		return err
	}
	lock.SetMaxWorkFactor(18)
	raw, err := cryptography.Decrypt(sealed, lock)
	if err != nil {
		return err
	}
	defer clear(raw)
	key, err := age.ParseHybridIdentity(strings.TrimSpace(string(raw)))
	if err != nil {
		return errors.New("expected a hybrid age identity")
	}
	w.personal = key
	return nil
}

func (w *wizard) credential(name string, data []byte, recipients ...age.Recipient) error {
	sealed, err := cryptography.Encrypt(data, recipients...)
	if err != nil {
		return err
	}
	return w.add(id("credentials", "Credential", name), spec{"encrypted": base64.StdEncoding.EncodeToString(sealed)})
}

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

func (w *wizard) shared() []age.Recipient {
	return []age.Recipient{w.personal.Recipient(), w.op.Recipient()}
}

func (w *wizard) ensureSharedCredential(name string) error {
	if _, err := w.Get(id("credentials", "Credential", name)); !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	cluster, err := w.cluster()
	if err != nil {
		return err
	}
	if cluster == "" || !w.yes("Generate Credential/"+name+" and share it with the "+cluster+" operator?", true) {
		return errors.New("provide an existing operator-shared Credential")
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

func (w *wizard) addCredential(name string, data []byte) error {
	defer clear(data)
	cluster, err := w.cluster()
	if err != nil {
		return err
	}
	if cluster != "" && w.yes("Also share with the cluster operator?", true) {
		if err := w.loadOperatorKey(cluster); err != nil {
			return err
		}
		return w.credential(name, data, w.shared()...)
	}
	return w.credential(name, data, w.personal.Recipient())
}

func (w *wizard) decrypt(name string, key age.Identity) ([]byte, error) {
	r, err := w.Get(id("credentials", "Credential", name))
	if err != nil {
		return nil, fmt.Errorf("Credential/%s: %w", name, err)
	}
	encoded, _ := r.Spec()["encrypted"].(string)
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("invalid encrypted credential")
	}
	return cryptography.Decrypt(data, key)
}
