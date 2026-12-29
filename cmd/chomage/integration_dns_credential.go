package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

func dnsCredential(w *wizard, provider string) (string, error) {
	name := strings.TrimSpace(w.read("Existing operator-shared Credential name (Enter to create a new Credential)", false))
	if w.err != nil {
		return "", w.err
	}
	if name != "" {
		if _, err := w.Get(id("credentials", "Credential", name)); err != nil {
			return "", fmt.Errorf("check Credential/%s: %w", name, err)
		}
		return name, nil
	}

	if provider == "" {
		provider = w.ask("ExternalDNS provider", "cloudflare")
	}
	name = w.ask("New Credential name", provider+"-dns")
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return "", errors.New("invalid Credential name")
	}
	if _, err := w.Get(id("credentials", "Credential", name)); err == nil {
		return "", fmt.Errorf("Credential/%s already exists", name)
	} else if !errors.Is(err, editor.ErrNotFound) {
		return "", err
	}
	cluster, err := w.cluster()
	if err != nil {
		return "", err
	}
	if cluster == "" {
		return "", errors.New("creating a DNS Credential requires a Cluster and its operator key")
	}
	if !w.yes("Share Credential/"+name+" with the "+cluster+" cluster operator?", true) {
		return "", errors.New("DNS requires a Credential shared with the cluster operator")
	}
	// Keep the package and Domain in the DNS file even when unlock selects
	// an identity file for the encrypted Credential.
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
	data, err := dnsAuth(w, provider)
	if err != nil {
		return "", err
	}
	defer clear(data)
	return name, w.credential(name, data, w.shared()...)
}

// Match the environment accepted by the DNS provider worker. Never include
// pasted lines or parser errors in diagnostics.
var dnsEnvKey = regexp.MustCompile("^[A-Z][A-Z0-9_]*$")

func dnsAuth(w *wizard, provider string) ([]byte, error) {
	var fields []string
	switch provider {
	case "cloudflare":
		token := strings.TrimSpace(w.read("Cloudflare API token (hidden, Enter for environment variables)", true))
		if w.err != nil {
			return nil, w.err
		}
		if token != "" {
			if strings.ContainsRune(token, 0) {
				return nil, errors.New("invalid Cloudflare token")
			}
			return json.Marshal(map[string]string{"CF_API_TOKEN": token})
		}
	case "aws":
		fields = []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_REGION", "AWS_SESSION_TOKEN"}
	case "ovh":
		fields = []string{"OVH_ENDPOINT", "OVH_APPLICATION_KEY", "OVH_APPLICATION_SECRET", "OVH_CONSUMER_KEY"}
	}

	fmt.Fprintln(w.out, "Paste provider variables as KEY=value or KEY: value, one per line. End with a blank line.")
	if len(fields) > 0 {
		fmt.Fprintln(w.out, "Or press Enter now to enter each field separately.")
	}
	env := map[string]string{}
	for {
		line := strings.TrimSpace(w.read("Provider variable (hidden)", true))
		if line == "" {
			break
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		i := strings.IndexAny(line, "=:")
		if i < 1 {
			return nil, errors.New("expected KEY=value or KEY: value")
		}
		key, value := strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
		if !dnsEnvKey.MatchString(key) || strings.HasPrefix(key, "LD_") || key == "AWS_EC2_METADATA_DISABLED" {
			return nil, errors.New("invalid or reserved provider variable name")
		}
		if _, exists := env[key]; exists {
			return nil, errors.New("duplicate provider variable")
		}
		if strings.HasPrefix(value, "'") || strings.HasPrefix(value, `"`) {
			if yaml.UnmarshalStrict([]byte(value), &value) != nil {
				return nil, errors.New("invalid quoted provider value")
			}
		}
		env[key] = value
	}
	if len(env) == 0 {
		for _, key := range fields {
			label := key
			if key == "AWS_SESSION_TOKEN" {
				label += " (optional)"
			}
			value := strings.TrimSpace(w.read(label+" (hidden)", true))
			if key == "AWS_SESSION_TOKEN" && value == "" {
				continue
			}
			env[key] = value
		}
	}
	if w.err != nil {
		return nil, w.err
	}
	if len(env) == 0 {
		return nil, errors.New("missing provider credentials")
	}
	for _, value := range env {
		if value == "" || strings.ContainsRune(value, 0) {
			return nil, errors.New("invalid or empty provider value")
		}
	}
	return json.Marshal(env)
}
