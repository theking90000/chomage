package delivery

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
)

func TestRepositoryFreshPlatformUsesTwoReviews(t *testing.T) {
	d := delegated(t, "write", false)
	k, ctx := d.k, t.Context()
	for _, o := range k.desired() {
		delete(d.live, key(o))
	}
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	p, err := k.planRepository(ctx, d.writer, d.state)
	must(t, err)
	var base []string
	for _, a := range changes {
		base = append(base, a.description())
	}
	reviews := 0
	confirm := func(_ intent.Config, revision string, summary []string) bool {
		reviews++
		return revision == oid && (reviews == 1 && slices.Equal(summary, base) ||
			reviews == 2 && slices.Equal(summary, p.summary))
	}
	must(t, k.authorize(false, changes, base, confirm))
	for _, a := range changes {
		must(t, k.apply(ctx, a))
	}
	if reviews != 1 || d.live[clientReader] != nil || d.live[clientWriter] != nil {
		t.Fatal("ordinary binding included repository delegation")
	}
	must(t, k.deliverRepository(ctx, p, confirm, false, &Result{}))
	if reviews != 2 || len(d.writes) != len(base)+len(d.objects) {
		t.Fatal("missing separate review on first installation")
	}
}

func TestRepositoryUnavailableChart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := delegated(t, "write", true)
		d.seed(2) // Namespace and OCI source only.
		delete(d.live[clientChart], "status")
		p, err := d.plan()
		must(t, err)
		start := time.Now()
		err = d.k.deliverRepository(t.Context(), p, agree, false, &Result{})
		if err == nil || time.Since(start) != 5*time.Minute || len(d.writes) != 0 {
			t.Fatal("chart wait did not enforce the consent deadline before delegation")
		}
	})
}

func TestRepositoryConsentExpiresBeforeDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := delegated(t, "write", true)
		d.seed(len(d.objects) - 2)
		p, err := d.plan()
		must(t, err)
		rechecked := false
		d.k.verifyRevision = func(context.Context) error {
			// A longer-lived delivery.json does not prolong delegation consent.
			time.Sleep(5 * time.Minute)
			rechecked = true
			return nil
		}
		err = d.k.deliverRepository(t.Context(), p, agree, false, &Result{})
		if !rechecked || err == nil || len(d.writes) > 0 || d.live[clientWriter] != nil {
			t.Fatal("dispatched a writer after approval expired during the final Git check")
		}
	})
}

func TestRepositoryDelegation(t *testing.T) {
	for _, access := range []string{"read", "write"} {
		t.Run(access, func(t *testing.T) {
			d := delegated(t, access, access == "read")
			ctx := t.Context()
			p, err := d.plan()
			must(t, err)
			var plan Result
			never := func(intent.Config, string, []string) bool {
				t.Fatal("unexpected confirmation")
				return false
			}
			must(t, d.k.deliverRepository(ctx, p, never, true, &plan))
			if p.first != 0 || !slices.Equal(p.summary, plan.Proposed) || len(d.writes) != 0 {
				t.Fatal("review must precede all changes")
			}
			approved := 0
			confirm := func(c intent.Config, head string, details []string) bool {
				approved++
				if head != oid || c.GitOps.Repository != d.k.config.GitOps.Repository || !slices.Equal(details, plan.Proposed) {
					t.Fatal("review scope changed")
				}
				summary := strings.Join(details, "\n")
				d.public(summary)
				app := c.Applications["console"]
				image, _ := app.RepositoryImage()
				for _, item := range []string{clientNS, access + " access", app.Package, app.Version, app.Repository.ChartDigest, image, "control plane"} {
					if !strings.Contains(summary, item) {
						t.Fatal("missing approval detail", item)
					}
				}
				if strings.Contains(summary, "dashboard writer") != (access == "write") {
					t.Fatal("wrong write access in approval")
				}
				details[0] = "altered"
				return true
			}
			var out Result
			must(t, d.k.deliverRepository(ctx, p, confirm, false, &out))
			d.public(string(encode(t, out)))
			if approved != 1 || out.Pending != "" || !slices.Equal(out.Proposed, plan.Proposed) || len(out.Applied) != len(p.objects) || len(d.writes) != len(p.objects) {
				t.Fatal("unexpected approval or execution")
			}
			for i, o := range p.objects {
				if d.writes[i] != "create "+key(o) {
					t.Fatal("unexpected write order")
				}
				if o.Kind != "Secret" {
					d.public(string(encode(t, o)))
				}
			}
			for key, expected := range map[string][]byte{clientReader: d.k.approval.identity, clientWriter: d.writer} {
				live := d.live[key]
				if len(expected) == 0 {
					if live != nil {
						t.Fatal("read-only access created a writer")
					}
					continue
				}
				enc := base64.StdEncoding.EncodeToString
				if live["immutable"] != true || len(child(live, "data")) != 3 ||
					field(live, "data", "repository") != enc([]byte(d.k.config.GitOps.Repository)) ||
					field(live, "data", "identity") != enc(expected) || field(live, "data", "known_hosts") != enc(d.k.approval.knownHosts) {
					t.Fatal("wrong credential or repository pin")
				}
			}
			// A running workload already occupies its requests. A read-only
			// second pass must not require enough memory for a second copy.
			d.state = reconcile.State{}
			next, err := d.plan()
			must(t, err)
			var again Result
			must(t, d.k.deliverRepository(ctx, next, never, false, &again))
			if next.first != len(p.objects) || len(d.writes) != len(p.objects) || again.Pending != "" || len(again.Proposed)+len(again.Applied) != 0 {
				t.Fatal("second run was not a no-op")
			}
		})
	}
}

func TestRepositoryRequiresSeparateLiveConsent(t *testing.T) {
	for _, mode := range []string{"nil", "refused", "earlier-consent", "canceled", "revoked", "host", "git", "cluster"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "write", mode != "earlier-consent")
			k := d.k
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p, err := d.plan()
			must(t, err)
			confirm := Confirm(agree)
			switch mode {
			case "nil":
				confirm = nil
			case "refused", "earlier-consent":
				if mode == "earlier-consent" {
					k.approval, err = k.approval.authorizedOnce(k.config)
					must(t, err)
				}
				confirm = func(intent.Config, string, []string) bool { return false }
			case "canceled":
				confirm = func(intent.Config, string, []string) bool { cancel(); return true }
			case "revoked":
				must(t, os.WriteFile(filepath.Join(k.approval.configDir, "delivery.json"), []byte("{}"), 0600))
			case "host":
				must(t, os.WriteFile(filepath.Join(k.approval.configDir, "known_hosts"), []byte("changed"), 0600))
			case "git":
				k.verifyRevision = func(context.Context) error { return errors.New("Git moved") }
			case "cluster":
				child(d.live["Namespace//kube-system"], "metadata")["uid"] = "11111111-1234-1234-1234-222222222222"
			}
			var result Result
			err = k.deliverRepository(ctx, p, confirm, false, &result)
			if err == nil || len(d.writes) != 0 {
				t.Fatal("delegation proceeded without current approval")
			}
			d.public(err.Error())
			d.public(string(encode(t, result)))
		})
	}
}

func TestRepositoryInterruptedWritesResumeFromVerifiedPrefix(t *testing.T) {
	for _, lost := range []string{"Namespace//" + clientNS, clientChart, clientGrant, clientReader, clientWriter, clientTarget} {
		t.Run(lost, func(t *testing.T) {
			d := delegated(t, "write", true)
			ctx := t.Context()
			p, err := d.plan()
			must(t, err)
			d.k.request = func(ctx context.Context, method, path string, data []byte) ([]byte, error) {
				reply, err := d.run(ctx, method, path, data)
				if method == "POST" && d.writes[len(d.writes)-1] == "create "+lost {
					reply[0] = '!' // Mutation succeeded. Its receipt was corrupted.
				}
				return reply, err
			}
			var out Result
			err = d.k.deliverRepository(ctx, p, agree, false, &out)
			if err == nil || len(d.writes) != len(out.Applied)+1 || d.writes[len(d.writes)-1] != "create "+lost {
				t.Fatal("unconfirmed change retried or treated as verified")
			}
			d.public(err.Error())
			d.public(string(encode(t, out)))
			d.k.request = d.run
			next, err := d.plan()
			must(t, err)
			if next.first != len(d.writes) {
				t.Fatal("resume skipped or repeated an operation")
			}
			remaining := len(p.objects) - next.first
			var resumed Result
			if remaining > 0 {
				if d.k.deliverRepository(ctx, next, nil, false, &Result{}) == nil || len(d.writes) != next.first {
					t.Fatal("resume reused an old approval")
				}
			}
			must(t, d.k.deliverRepository(ctx, next, agree, false, &resumed))
			if len(resumed.Applied) != remaining || len(d.writes) != len(p.objects) || resumed.Pending != "" {
				t.Fatal("incomplete resume")
			}
		})
	}
}

func TestRepositoryRequiresDedicatedKey(t *testing.T) {
	for _, mode := range []string{"missing", "same-as-reader", "read-with-writer", "absent-with-writer"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "write", true)
			switch mode {
			case "missing":
				d.writer = nil
			case "same-as-reader":
				d.writer = slices.Clone(d.k.approval.identity)
			case "read-with-writer":
				d.k.config.Applications["console"].Repository.Access = "read"
			case "absent-with-writer":
				delete(d.k.config.Applications, "console")
			}
			if _, err := d.plan(); err == nil || len(d.writes) != 0 {
				t.Fatal("accepted conflicting Git roles")
			}
		})
	}
}

func TestRepositoryPlacement(t *testing.T) {
	for _, mode := range []string{"no-toleration", "unready", "unhealthy", "unknown", "negative", "full", "wrong-units", "ambiguous", "zero"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "read", false)
			node := d.state.Machines["beacon"]
			values := d.k.config.Applications["console"].Values
			switch mode {
			case "no-toleration":
				delete(values, "tolerateControlPlane")
			case "unready":
				node.Ready = false
			case "unhealthy":
				node.Healthy = false
			case "unknown":
				node.Memory = nil
			case "negative":
				node.Memory.RequestedMiB = -1
			case "full":
				node.Memory.RequestedMiB++
			default:
				child(child(values, "resources"), "requests")["memory"] = map[string]string{
					"wrong-units": "1Gi", "ambiguous": "032Mi", "zero": "0Mi",
				}[mode]
			}
			d.state.Machines["beacon"] = node
			if _, err := d.plan(); err == nil || len(d.writes) > 0 {
				t.Fatal("created a repository plan without verified capacity")
			}
		})
	}
}

func TestRepositoryWithdrawal(t *testing.T) {
	d := delegated(t, "read", true)
	d.seed(len(d.objects))
	delete(d.k.config.Applications, "console")
	for _, retained := range []string{clientTarget, "Namespace//" + clientNS} {
		if err := d.k.deliverRepository(t.Context(), repositoryPlan{}, nil, false, &Result{}); err == nil || !strings.Contains(err.Error(), "revoke") {
			t.Fatal("ignored retained access")
		}
		delete(d.live, retained)
	}
	must(t, d.k.checkRetainedAccess(t.Context()))
	if len(d.writes) != 0 {
		t.Fatal("withdrawal deleted a credential")
	}
	for _, ns := range []*string{&d.k.config.GitOps.SyncNamespace, &d.k.config.GitOps.WorkloadNamespace} {
		previous := *ns
		*ns = clientNS
		if flux.CheckRepositoryClient(d.k.config) == nil {
			t.Fatal("ordinary binding could adopt a former repository namespace")
		}
		*ns = previous
	}
}
