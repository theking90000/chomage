package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ovh/go-ovh/ovh"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/external-dns/endpoint"
	externaldns "sigs.k8s.io/external-dns/pkg/apis/externaldns"
	"sigs.k8s.io/external-dns/provider/aws"
	"sigs.k8s.io/external-dns/provider/cloudflare"
	"sigs.k8s.io/external-dns/provider/factory"
	"sigs.k8s.io/yaml"
)

var envName = regexp.MustCompile("^[A-Z][A-Z0-9_]*$")

// SDKs read process-wide variables and some terminate the process on errors.
// Never inherit the controller environment or forward SDK logs to diagnostics.
func runProvider(ctx context.Context, z zone) string {
	if len(validation.IsDNS1123Subdomain(z.Credential)) != 0 {
		return "InvalidCredential"
	}
	data, err := os.ReadFile(filepath.Join("/providers", z.Credential))
	if err != nil {
		return "CredentialUnavailable"
	}
	var vars map[string]string
	if yaml.UnmarshalStrict(data, &vars) != nil || len(vars) == 0 {
		return "InvalidCredential"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		return "WorkerFailed"
	}
	cmd := exec.CommandContext(ctx, exe, "provider")
	cmd.Env = []string{"AWS_EC2_METADATA_DISABLED=true"}
	for k, v := range vars {
		if !envName.MatchString(k) || strings.HasPrefix(k, "LD_") || k == "AWS_EC2_METADATA_DISABLED" {
			return "InvalidCredential"
		}
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	input, _ := json.Marshal(z)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return "WorkerFailed"
	}
	var result reply
	if json.Unmarshal(out, &result) != nil || len(result.Bindings) != len(z.Bindings) || result.Reason == "" {
		return "WorkerFailed"
	}
	copy(z.Bindings, result.Bindings)
	return result.Reason
}

type reply struct {
	Reason   string
	Bindings []*binding
}

func worker() {
	var z zone
	if json.NewDecoder(os.Stdin).Decode(&z) != nil {
		os.Exit(1)
	}
	reason := publish(context.Background(), z)
	_ = json.NewEncoder(os.Stdout).Encode(reply{reason, z.Bindings})
}

func publish(ctx context.Context, z zone) string {
	cfg := externaldns.NewConfig()
	// Parse the same EXTERNAL_DNS_* environment as the CLI. The required
	// source flag only satisfies the parser. No source or registry is started.
	if cfg.ParseFlags([]string{"--source=service", "--provider=" + z.Provider}) != nil || cfg.Provider == externaldns.ProviderInMemory || cfg.Provider != z.Provider {
		return "InvalidProvider"
	}
	if endpointName := os.Getenv("OVH_ENDPOINT"); endpointName != "" {
		cfg.OVHEndpoint = endpointName
	}
	cfg.AWSZoneMatchParent = false
	cfg.AWSPreferCNAME = true
	cfg.ProviderCacheTime = 0
	// Some drivers apply the domain filter to individual records as well as zones.
	filter := endpoint.NewDomainFilter([]string{z.Name})
	switch z.Provider {
	case externaldns.ProviderCloudflare, externaldns.ProviderOVH, externaldns.ProviderAWS:
		filter = endpoint.NewRegexDomainFilter(regexp.MustCompile("(?i)^"+regexp.QuoteMeta(z.Name)+"$"), nil)
	case externaldns.ProviderRFC2136:
		if !cfg.RFC2136AXFR {
			return "ZoneTransferRequired"
		}
		cfg.RFC2136Zone = []string{z.Name}
	}

	// OVH Records returns an empty list for both missing and empty zones.
	if z.Provider == externaldns.ProviderOVH {
		client, err := ovh.NewEndpointClient(cfg.OVHEndpoint)
		if err != nil {
			return "ProviderUnavailable"
		}
		var names []string
		if client.GetWithContext(ctx, "/domain/zone", &names) != nil || !slices.Contains(names, z.Name) {
			return "ZoneUnavailable"
		}
	}
	p, err := factory.Select(ctx, cfg, filter)
	if err != nil {
		return "ProviderUnavailable"
	}
	// Route 53 may expose both public and private zones with the same name.
	// Cloudflare bypasses the domain filter when a zone ID is configured.
	if wrapper, ok := p.(*factory.AliasNormalizingMiddleware); ok {
		switch driver := wrapper.Provider.(type) {
		case *aws.AWSProvider:
			zones, err := driver.Zones(ctx)
			if err != nil || len(zones) != 1 {
				return "ZoneUnavailable"
			}
		case *cloudflare.CloudFlareProvider:
			zones, err := driver.Zones(ctx)
			if err != nil || len(zones) != 1 || !filter.Match(zones[0].Name) {
				return "ZoneUnavailable"
			}
		}
	}
	return reconcile(ctx, p, z)
}
