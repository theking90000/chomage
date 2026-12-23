package webhook

import (
	"context"
	"encoding/json"
	"net"
	"os/exec"
	"regexp"
	"time"

	"github.com/theking90000/chomage/applications/dns/operator/evidence"
)

const address = "127.0.0.1:8888"

var envName = regexp.MustCompile("^[A-Z_][A-Z_0-9]*$")

// The administrator binds one Key to one external account and zone. The
// ExternalDNS Provider interface exposes records, not an account directory.
type credential struct {
	Provider, Domain, AccountID, ZoneID string
	Env                                 map[string]string
}

// ExternalDNS serves its built-in provider on a fixed loopback port. Run
// exactly one process at a time in this single-container Pod. In server mode
// ExternalDNS never runs its autonomous sync loop. No credential appears in
// command arguments, output or the parent process environment.
func launch(ctx context.Context, z evidence.Zone, key []byte, binary string) (binding, func(), error) {
	var c credential
	if json.Unmarshal(key, &c) != nil || c.Provider != z.Provider || c.Domain != z.Domain || z.ZoneID != "" && z.ZoneID != c.ZoneID || z.AccountID != "" && z.AccountID != c.AccountID || len(c.Env) == 0 {
		return binding{}, nil, errWebhook
	}
	z.ZoneID, z.AccountID = c.ZoneID, c.AccountID
	if z.Validate() != nil {
		return binding{}, nil, errWebhook
	}
	cmd := exec.CommandContext(ctx, binary, "--webhook-server", "--source=empty", "--policy=create-only", "--metrics-address=127.0.0.1:0", "--provider-cache-time=0s", "--provider="+z.Provider, "--domain-filter="+z.Domain, "--zone-id-filter="+z.ZoneID)
	for k, v := range c.Env {
		if !envName.MatchString(k) {
			return binding{}, nil, errWebhook
		}
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return binding{}, nil, errWebhook
	}
	listener.Close()
	if cmd.Start() != nil {
		return binding{}, nil, errWebhook
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	stop := func() { cmd.Process.Kill(); <-done }
	b := binding{zone: z, url: "http://" + address}
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			stop()
			return binding{}, nil, errWebhook
		case <-done:
			return binding{}, nil, errWebhook
		case <-ticker.C:
			var scope struct {
				Include, Exclude           []string
				RegexInclude, RegexExclude string
			}
			if b.request(ctx, "/", nil, &scope) != nil {
				continue
			}
			// Some built-in providers return the empty BaseProvider filter.
			if len(scope.Include) > 1 || len(scope.Include) == 1 && scope.Include[0] != z.Domain || len(scope.Exclude) != 0 || scope.RegexInclude != "" || scope.RegexExclude != "" {
				stop()
				return binding{}, nil, errWebhook
			}
			return b, stop, nil
		}
	}
}
