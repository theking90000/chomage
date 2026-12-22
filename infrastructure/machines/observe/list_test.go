package observe

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

const (
	moreNodes = "/api/v1/nodes?continue=next&limit=100"
	morePods  = "/api/v1/pods?continue=next&limit=100"
)

func page(kind, token string, items ...string) string {
	return fmt.Sprintf(`{"apiVersion":"v1","kind":%q,"metadata":{"resourceVersion":"snapshot","continue":%q},"items":[%s]}`, kind, token, strings.Join(items, ","))
}

func TestPagedMembership(t *testing.T) {
	c, _ := memberViews(t, memberIntent(t, instance.Prepared))
	f := memberTranscript(t, c)
	want, err := membership(t.Context(), f, c)
	mustMember(t, err)
	var nodes struct{ Items []json.RawMessage }
	mustMember(t, json.Unmarshal([]byte(f.kubeData[nodesPath]), &nodes))
	f.kubeData[nodesPath] = page("NodeList", "next", string(nodes.Items[0]))
	f.kubeData[moreNodes] = page("NodeList", "", string(nodes.Items[1]))
	got, err := membership(t.Context(), f, c)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("lost a registered machine", got, err)
	}
	check := buildCheck(t, c, nil)
	f.kubeData[podsPath] = page("PodList", "next")
	f.kubeData[morePods] = page("PodList", "")
	if _, err := check.observe(t.Context(), f); err != nil {
		t.Fatal("admission rejected a complete snapshot", err)
	}
	f.kubeData[morePods] = ""
	if boot, err := check.observe(t.Context(), f); boot != "" || !errors.Is(err, errMembers) || !strings.Contains(err.Error(), "pod inventory") {
		t.Fatal("admission accepted partial Pod evidence", boot, err)
	}
	f.kubeData[moreNodes] = ""
	if partial, err := membership(t.Context(), f, c); !errors.Is(err, errMembers) || partial.Nodes != nil || partial.UID != "" {
		t.Fatal("partial membership could authorize installation", partial, err)
	}
}

func TestPagedPodRequests(t *testing.T) {
	c, f := newFake(t)
	// Field ownership entries for environment variables are case-sensitive.
	const first = `{
		"metadata":{"namespace":"default","name":"api","managedFields":[
			{"fieldsV1":{"f:spec":{"f:containers":{"k:{\"name\":\"app\"}":{"f:env":{
				"k:{\"name\":\"HTTP_PROXY\"}":{}, "k:{\"name\":\"http_proxy\"}":{}
			}}}}}}
		]},
		"spec":{"nodeName":"talos-alpha","containers":[{"name":"app","resources":{"requests":{"memory":"1200Mi"}}}]}
	}`
	const last = `{
		"metadata":{"namespace":"kube-system","name":"kube-apiserver-talos-alpha"},
		"spec":{"nodeName":"talos-alpha","containers":[{"name":"kube-apiserver","resources":{"requests":{"memory":"128Mi"}}}]}
	}`
	f.ks[podsPath] = page("PodList", "", first, last)
	want := discover(t.Context(), f, c)
	f.ks[podsPath] = page("PodList", "next", first)
	f.ks[morePods] = page("PodList", "", last)
	got := discover(t.Context(), f, c)
	memory := got.State.Machines["beacon"].Memory
	if !reflect.DeepEqual(got, want) || memory == nil || memory.RequestedMiB != 1328 || got.ControlPlaneMemory["beacon"]["kube-apiserver"] != "128Mi" {
		t.Fatal("pagination changed the memory observations", got)
	}
	for name, second := range map[string]string{
		"read failure":     "",
		"changed snapshot": strings.Replace(f.ks[morePods], "snapshot", "other", 1),
		"repeated token":   page("PodList", "next", last),
		"repeated Pod":     page("PodList", "", first),
		"wrong kind":       page("NodeList", ""),
		"missing items":    strings.Replace(f.ks[morePods], `"items"`, `"missing"`, 1),
		"ambiguous list":   strings.Replace(f.ks[morePods], `"items":`, `"Items":[],"items":`, 1),
		"incomplete end":   strings.Replace(f.ks[morePods], `"continue":""`, `"remainingItemCount":1`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			f.ks[morePods] = second
			d := discover(t.Context(), f, c)
			if len(d.Issues) != 1 || d.Issues[0].Reason != "memory requests unavailable" ||
				d.State.Machines["beacon"].Memory != nil || len(d.ControlPlaneMemory) != 0 {
				t.Fatal("partial requests became usable evidence", d)
			}
		})
	}
}

func TestReplacementChecksLastPageAndKeepsSelector(t *testing.T) {
	const (
		first = "/api/v1/pods?fieldSelector=spec.nodeName%3Dtalos-east&limit=100"
		last  = "/api/v1/pods?continue=a%2Bb%2Fc%3D%26&fieldSelector=spec.nodeName%3Dtalos-east&limit=100"
		pod   = `{"spec":{"nodeName":"talos-east"},"status":{"phase":"Running"}}`
	)
	_, f := newFake(t)
	// A filtered page can be empty and still have a continuation token.
	f.ks[first] = page("PodList", "a+b/c=&")
	f.ks[last] = page("PodList", "", pod)
	if err := checkWorkloads(t.Context(), f, "talos-east"); err == nil || !strings.Contains(err.Error(), "drain workloads") {
		t.Fatal("missed a workload on the last page", err)
	}
	f.ks[last] = ""
	if err := checkWorkloads(t.Context(), f, "talos-east"); err == nil || !strings.Contains(err.Error(), "cannot verify") {
		t.Fatal("incomplete evidence allowed replacement", err)
	}
	f.ks[last] = page("PodList", "", strings.Replace(pod, `"phase":"Running"`, `"phase":"Running","Phase":"Succeeded"`, 1))
	if err := checkWorkloads(t.Context(), f, "talos-east"); err == nil {
		t.Fatal("ambiguous workload status allowed replacement")
	}
	f.ks[last] = page("PodList", "", strings.Replace(pod, "Running", "Succeeded", 1))
	if err := checkWorkloads(t.Context(), f, "talos-east"); err != nil {
		t.Fatal("completed workload blocked replacement", err)
	}
}
