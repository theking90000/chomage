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

	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestRepositoryFreshPlatformRechecksSource(t *testing.T) {
	d := delegated(t, "write")
	k, ctx := d.k, t.Context()
	for _, o := range k.desired() {
		delete(d.live, key(o))
	}
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	p, err := k.planRepository(ctx, d.writer, d.state)
	must(t, err)
	checks := 0
	k.verifySource = func(ctx context.Context) error { checks++; return ctx.Err() }
	must(t, k.checkSource(ctx))
	for _, a := range changes {
		must(t, k.apply(ctx, a))
	}
	if checks != 1 || d.live[clientReader] != nil || d.live[clientWriter] != nil {
		t.Fatal("ordinary binding included repository delegation")
	}
	must(t, k.deliverRepository(ctx, p, false, &Result{}))
	if checks != 2 || len(d.writes) != len(changes)+len(d.objects) {
		t.Fatal("missing Git recheck on first installation")
	}
}

func TestRepositoryUnavailableChart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := delegated(t, "write")
		d.seed(2) // Namespace and OCI source only.
		delete(d.live[clientChart], "status")
		p, err := d.plan()
		must(t, err)
		start := time.Now()
		err = d.k.deliverRepository(t.Context(), p, false, &Result{})
		if err == nil || time.Since(start) != 5*time.Minute || len(d.writes) != 0 {
			t.Fatal("chart wait did not enforce the write deadline before delegation")
		}
	})
}

func TestRepositoryChecksRemoteAfterChartWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := delegated(t, "write")
		d.seed(2)
		status := d.live[clientChart]["status"]
		delete(d.live[clientChart], "status")
		p, err := d.plan()
		must(t, err)
		moved := errors.New("main advanced while fetching chart")
		d.k.verifySource = func(ctx context.Context) error {
			if d.live[clientChart]["status"] != nil {
				return moved
			}
			return ctx.Err()
		}
		time.AfterFunc(time.Second, func() { d.live[clientChart]["status"] = status })
		err = d.k.deliverRepository(t.Context(), p, false, &Result{})
		if !errors.Is(err, moved) || len(d.writes) > 0 {
			t.Fatal("delegation continued with stale Git revision", err)
		}
	})
}

// Model the instant after the deadline and before Done has been closed.
type pendingCancellation struct {
	context.Context
	deadline time.Time
}

func (c pendingCancellation) Deadline() (time.Time, bool) { return c.deadline, true }

func TestDispatchWithPendingCancellation(t *testing.T) {
	ctx := pendingCancellation{t.Context(), time.Now()}
	k := client{request: func(context.Context, string, string, []byte) ([]byte, error) {
		t.Fatal("sent a request after its deadline")
		return nil, nil
	}}
	if _, err := k.call(ctx, "POST", "/test", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestRepositoryDeadlineBeforeDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := delegated(t, "write")
		d.seed(len(d.objects) - 2)
		p, err := d.plan()
		must(t, err)
		rechecked := false
		d.k.verifyRevision = func(context.Context) error {
			// A blocked local check must not outlive the delegation deadline.
			time.Sleep(5 * time.Minute)
			rechecked = true
			return nil
		}
		err = d.k.deliverRepository(t.Context(), p, false, &Result{})
		if !rechecked || !errors.Is(err, context.DeadlineExceeded) || len(d.writes) > 0 || d.live[clientWriter] != nil {
			t.Fatalf("final Git check reached=%t, writes=%d, error=%v", rechecked, len(d.writes), err)
		}
	})
}

func TestRepositoryDelegation(t *testing.T) {
	for _, access := range []string{"read", "write"} {
		t.Run(access, func(t *testing.T) {
			d := delegated(t, access)
			ctx := t.Context()
			p, err := d.plan()
			must(t, err)
			var plan Result
			saved := d.k.verifySource
			d.k.verifySource = nil
			must(t, d.k.deliverRepository(ctx, p, true, &plan))
			if p.first != 0 || !slices.Equal(p.summary, plan.Proposed) || len(d.writes) != 0 {
				t.Fatal("review must precede all changes")
			}
			d.k.verifySource = saved
			c := d.k.config
			summary := strings.Join(plan.Proposed, "\n")
			d.public(summary)
			app := c.Applications["console"]
			image, _ := app.RepositoryImage()
			for _, item := range []string{clientNS, access + " access", app.Package.Name, app.Version, app.Repository.ChartDigest, image, "control plane"} {
				if !strings.Contains(summary, item) {
					t.Fatal("missing plan detail", item)
				}
			}
			if strings.Contains(summary, "dashboard writer") != (access == "write") {
				t.Fatal("wrong write access in plan")
			}
			var out Result
			must(t, d.k.deliverRepository(ctx, p, false, &out))
			d.public(string(encode(t, out)))
			if out.Pending != "" || !slices.Equal(out.Proposed, plan.Proposed) || len(out.Applied) != len(p.objects) || len(d.writes) != len(p.objects) {
				t.Fatal("unexpected plan or execution")
			}
			for i, o := range p.objects {
				if d.writes[i] != "create "+key(o) {
					t.Fatal("unexpected write order")
				}
				if o.Kind != "Secret" {
					d.public(string(encode(t, o)))
				}
			}
			for key, expected := range map[string][]byte{clientReader: d.k.credentials.identity, clientWriter: d.writer} {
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
					field(live, "data", "identity") != enc(expected) || field(live, "data", "known_hosts") != enc(d.k.credentials.knownHosts) {
					t.Fatal("wrong credential or repository pin")
				}
			}
			// A running workload already occupies its requests. A read-only
			// second pass must not require enough memory for a second copy.
			d.state = reconcile.State{}
			next, err := d.plan()
			must(t, err)
			var again Result
			d.k.verifySource = nil
			must(t, d.k.deliverRepository(ctx, next, false, &again))
			if next.first != len(p.objects) || len(d.writes) != len(p.objects) || again.Pending != "" || len(again.Proposed)+len(again.Applied) != 0 {
				t.Fatal("second run was not a no-op")
			}
		})
	}
}

func TestRepositoryRequiresFreshEvidence(t *testing.T) {
	for _, mode := range []string{"missing", "remote", "canceled", "reader", "host", "git", "cluster"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "write")
			k := d.k
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p, err := d.plan()
			must(t, err)
			switch mode {
			case "missing":
				k.verifySource = nil
			case "remote":
				k.verifySource = func(context.Context) error { return errors.New("remote moved") }
			case "canceled":
				cancel()
			case "reader":
				must(t, os.WriteFile(filepath.Join(k.credentials.configDir, "git-reader"), []byte("changed"), 0600))
			case "host":
				must(t, os.WriteFile(filepath.Join(k.credentials.configDir, "known_hosts"), []byte("changed"), 0600))
			case "git":
				k.verifyRevision = func(context.Context) error { return errors.New("Git moved") }
			case "cluster":
				child(d.live["Namespace//kube-system"], "metadata")["uid"] = "11111111-1234-1234-1234-222222222222"
			}
			var result Result
			err = k.deliverRepository(ctx, p, false, &result)
			if err == nil || len(d.writes) != 0 {
				t.Fatal("delegation proceeded without a verified source")
			}
			d.public(err.Error())
			d.public(string(encode(t, result)))
		})
	}
}

func TestRepositoryInterruptedWritesResumeFromVerifiedPrefix(t *testing.T) {
	for _, lost := range []string{"Namespace//" + clientNS, clientChart, clientGrant, clientReader, clientWriter} {
		t.Run(lost, func(t *testing.T) {
			d := delegated(t, "write")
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
			err = d.k.deliverRepository(ctx, p, false, &out)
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
				d.k.verifySource = nil
				if d.k.deliverRepository(ctx, next, false, &Result{}) == nil || len(d.writes) != next.first {
					t.Fatal("resume reused stale evidence")
				}
			}
			d.k.verifySource = context.Context.Err
			must(t, d.k.deliverRepository(ctx, next, false, &resumed))
			if len(resumed.Applied) != remaining || len(d.writes) != len(p.objects) || resumed.Pending != "" {
				t.Fatal("incomplete resume")
			}
		})
	}
}

func TestRepositoryRequiresDedicatedKey(t *testing.T) {
	for _, mode := range []string{"missing", "same-as-reader", "read-with-writer", "absent-with-writer"} {
		t.Run(mode, func(t *testing.T) {
			d := delegated(t, "write")
			switch mode {
			case "missing":
				d.writer = nil
			case "same-as-reader":
				d.writer = slices.Clone(d.k.credentials.identity)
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
			d := delegated(t, "read")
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
	d := delegated(t, "read")
	d.seed(len(d.objects))
	delete(d.k.config.Applications, "console")
	child(d.live[gitRepo], "spec")["interval"] = "2m0s"
	changes, err := d.k.inspectAll(t.Context(), d.k.desired())
	must(t, err)
	if len(changes) != 1 || key(changes[0].object) != gitRepo {
		t.Fatal("expected unrelated GitRepository drift")
	}
	for _, retained := range []string{clientTarget, "Namespace//" + clientNS} {
		if _, err := d.k.planRepository(t.Context(), nil, d.state); err == nil || !strings.Contains(err.Error(), "revoke") {
			t.Fatal("ignored retained access while planning repairs", err)
		}
		if err := d.k.deliverRepository(t.Context(), repositoryPlan{}, false, &Result{}); err == nil || !strings.Contains(err.Error(), "revoke") {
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
