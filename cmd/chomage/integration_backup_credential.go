package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/theking90000/chomage/applications/backup/config"
	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
	strictjson "sigs.k8s.io/json"
)

func backupCredential(w *wizard, repository string) (string, error) {
	create := w.yes("Create a new Credential?", true)
	var name string
	if create {
		name = w.ask("New Credential name", "backup-"+repository)
	} else {
		name = w.ask("Existing operator-shared Credential name", "")
	}
	if w.err != nil {
		return "", w.err
	}
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return "", errors.New("invalid Credential name")
	}
	_, err := w.Get(id("credentials", "Credential", name))
	if !create {
		if err != nil {
			return "", fmt.Errorf("check Credential/%s: %w", name, err)
		}
		return name, nil
	}
	if err == nil {
		return "", fmt.Errorf("Credential/%s already exists", name)
	}
	if !errors.Is(err, editor.ErrNotFound) {
		return "", err
	}
	cluster, err := w.cluster()
	if err != nil {
		return "", err
	}
	if cluster == "" {
		return "", errors.New("creating a Backup Credential requires a Cluster and its operator key")
	}
	if !w.yes("Share Credential/"+name+" with the "+cluster+" cluster operator?", true) {
		return "", errors.New("Backup requires a Credential shared with the cluster operator")
	}
	// Unlock selects the identity file. Keep the repository beside Package/backup.
	beside := w.beside
	defer func() { w.beside = beside }()
	if w.personal == nil {
		if err := w.unlock(); err != nil {
			return "", err
		}
	}
	if err := w.loadOperatorKey(cluster); err != nil {
		return "", err
	}
	data, err := backupAuth(w)
	if err != nil {
		return "", err
	}
	defer clear(data)
	return name, w.credential(name, data, w.shared()...)
}

func backupAuth(w *wizard) ([]byte, error) {
	fmt.Fprintln(w.out, "Paste RESTIC_PASSWORD, AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY as JSON or one KEY=VALUE per line. End with a blank line.")
	fmt.Fprintln(w.out, "Optional fields are AWS_SESSION_TOKEN and AWS_DEFAULT_REGION.")
	var raw bytes.Buffer
	defer func() { clear(raw.Bytes()) }()
	for {
		line := w.read("Credential input (hidden)", true)
		if w.err != nil {
			return nil, w.err
		}
		if strings.TrimSpace(line) == "" {
			break
		}
		if raw.Len()+len(line)+1 > 128<<10 {
			return nil, errors.New("credential exceeds 128 KiB")
		}
		raw.WriteString(line)
		raw.WriteByte('\n')
	}
	return parseBackupAuth(raw.Bytes())
}

// Never include input, unknown keys or parser diagnostics in errors.
func parseBackupAuth(raw []byte) ([]byte, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("invalid credential text")
	}
	values := map[string]string{}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		issues, err := strictjson.UnmarshalStrict(raw, &values)
		if err != nil || len(issues) != 0 {
			return nil, errors.New("expected a JSON object with unique keys and string values")
		}
	} else {
		for line := range strings.Lines(string(raw)) {
			key, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
			if !ok {
				return nil, errors.New("expected one KEY=VALUE per line")
			}
			key = strings.TrimSpace(key)
			if _, exists := values[key]; exists {
				return nil, errors.New("duplicate credential field")
			}
			values[key] = value
		}
	}
	keys := config.CredentialKeys()
	for key, value := range values {
		if !slices.Contains(keys, key) {
			return nil, errors.New("unsupported backup credential field")
		}
		if value == "" || strings.ContainsRune(value, 0) {
			return nil, errors.New("empty or invalid credential value")
		}
	}
	for _, key := range keys {
		if !config.Optional(key) && values[key] == "" {
			return nil, fmt.Errorf("missing required credential field %s", key)
		}
	}
	return json.Marshal(values)
}
