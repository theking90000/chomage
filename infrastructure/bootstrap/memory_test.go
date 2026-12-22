package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func dnsFixture(memory string, generation, observed int) []byte {
	return []byte(fmt.Sprintf(`{"apiVersion":"apps/v1","kind":"Deployment",
    "metadata":{"name":"coredns","namespace":"kube-system","uid":"78591404-c5b9-453b-a553-186dc2b343a5","resourceVersion":"14","generation":%d,
    "labels":{"k8s-app":"kube-dns"},"managedFields":[{"manager":"talos"}]},
    "spec":{"replicas":2,"template":{"spec":{"serviceAccountName":"coredns","containers":[{"name":"coredns","resources":{"requests":{"memory":%q}}}]}}},
    "status":{"observedGeneration":%d,"replicas":2,"updatedReplicas":2,"readyReplicas":2,"availableReplicas":2}}`, generation, memory, observed))
}

func TestCoreDNSReadbackAndResume(t *testing.T) {
	for _, test := range []string{"patch", "lost-reply", "resume", "ready", "foreign", "stale-source", "replaced", "reverted", "superseded", "old-pods", "failed", "unknown"} {
		t.Run(test, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				initial := dnsFixture("70Mi", 3, 3)
				switch test {
				case "resume":
					initial = dnsFixture("32Mi", 4, 3)
				case "ready":
					initial = dnsFixture("32Mi", 4, 4)
				case "foreign":
					initial = []byte(strings.Replace(string(initial), "talos", "foreign", 1))
				}
				reads, writes, checks := 0, 0, 0
				request := func(_ context.Context, verb, path string, body []byte, _ int64) ([]byte, error) {
					if verb == "PATCH" {
						writes++
						var ops []map[string]string
						if checks != 1 || writes != 1 || path != dnsPath+"?fieldManager=chomage-bootstrap" || json.Unmarshal(body, &ops) != nil || len(ops) != 4 ||
							ops[0]["path"] != "/metadata/uid" || ops[1]["value"] != "14" || ops[2]["value"] != "70Mi" || ops[3]["value"] != "32Mi" {
							t.Fatal("missing source or conditional patch guard")
						}
						if test == "lost-reply" {
							return nil, context.DeadlineExceeded
						}
						return dnsFixture("32Mi", 4, 4), nil
					}
					if verb != "GET" || path != dnsPath {
						t.Fatal("unexpected request")
					}
					reads++
					if reads == 1 {
						return initial, nil
					}
					ready := string(dnsFixture("32Mi", 4, 4))
					switch test {
					case "replaced":
						return []byte(strings.Replace(ready, "78591404", "78591405", 1)), nil
					case "reverted":
						return dnsFixture("70Mi", 4, 4), nil
					case "superseded":
						return dnsFixture("32Mi", 5, 5), nil
					case "unknown":
						return nil, errors.New("unavailable")
					case "old-pods":
						return []byte(strings.Replace(ready, `"replicas":2,"updatedReplicas"`, `"replicas":3,"updatedReplicas"`, 1)), nil
					case "failed":
						return []byte(strings.Replace(ready, `"status":{`, `"status":{"conditions":[{"type":"Progressing","status":"False","reason":"ProgressDeadlineExceeded"}],`, 1)), nil
					}
					if reads == 2 {
						return dnsFixture("32Mi", 4, 3), nil
					}
					return []byte(ready), nil
				}
				state, err := readDNS(t.Context(), request)
				if err != nil || writes != 0 {
					t.Fatal("planning DNS", err)
				}
				err = state.reconcile(t.Context(), request, func(context.Context) error {
					checks++
					if test == "stale-source" {
						return errors.New("stale")
					}
					return nil
				})
				switch test {
				case "ready", "foreign":
					if err != nil || reads != 1 || writes != 0 || checks != 0 {
						t.Fatal("unnecessary change", err)
					}
				case "resume", "lost-reply", "patch":
					if err != nil || reads != 3 || writes != checks || (test == "resume") != (writes == 0) {
						t.Fatal("unverified rollout or repeated patch", err)
					}
				case "stale-source":
					if err == nil || writes != 0 {
						t.Fatal("applied stale source")
					}
				default:
					if err == nil || writes != 1 || reads < 2 {
						t.Fatal("trusted patch result or replayed a write")
					}
				}
			})
		})
	}
}

func TestPlanMemoryPerControlPlane(t *testing.T) {
	c := instance.Config{Machines: map[string]coreapi.Machine{
		"a": {Role: "controlplane"}, "b": {Role: "controlplane"}, "c": {Role: "controlplane"},
	}}
	d := observe.Discovery{ControlPlaneMemory: map[string]map[string]string{
		"a": {"kube-apiserver": "384Mi"}, "b": {"kube-apiserver": "512Mi"}, "c": {"kube-apiserver": "384Mi"},
	}}
	var p reconcile.Plan
	planMemory(&p, memoryTargets(c, d), dnsState{})
	if len(p.Changes) != 1 || p.Changes[0].Target != "b" {
		t.Fatal("expected a memory change only on b", p)
	}
	d.ControlPlaneMemory["b"]["kube-apiserver"] = "384Mi"
	p = reconcile.Plan{}
	planMemory(&p, memoryTargets(c, d), dnsState{})
	if !p.Converged() {
		t.Fatal("second pass still proposed changes", p)
	}
}
