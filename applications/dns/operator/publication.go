package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	errors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/operator/evidence"
	"github.com/theking90000/chomage/applications/dns/operator/plan"
)

type images struct{ verifier, external, namespace string }

// The writer only sees a complete protected source. While reconstructing
// missing children the Job is read-only, even for an empty cluster.
type inventoryCheck struct {
	Zone           evidence.Zone
	ZoneUID        string
	ExplicitZoneID bool
	Revisions      []string
	Sets, Missing  []evidence.Set
}

func (q inventoryCheck) args() []string {
	z := q.Zone
	args := []string{
		"--once", "--source=crd", "--namespace=" + z.Namespace(),
		"--provider=" + z.Provider, "--domain-filter=" + z.Domain,
		"--registry=txt", "--txt-owner-id=" + z.OwnerID(), "--txt-prefix=" + evidence.TXTPrefix,
		"--policy=sync", "--log-level=error",
	}
	if q.ExplicitZoneID {
		args = append(args, "--zone-id-filter="+z.ZoneID)
	}
	for _, t := range []string{"A", "AAAA", "CNAME", "TXT", "SRV"} {
		args = append(args, "--managed-record-types="+t)
	}
	return args
}

func verifyProvider() bool {
	logrus.SetOutput(io.Discard)
	var q inventoryCheck
	if json.Unmarshal([]byte(os.Getenv("DNS_INVENTORY")), &q) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	before := os.Args[1] == "preflight"
	if !q.Zone.Check(ctx, q.args(), q.Sets, q.Missing, before) {
		return false
	}
	if !before {
		return true
	}
	// A queued Job must never sync an empty or replaced source namespace.
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return false
	}
	c, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return false
	}
	return q.current(ctx, c)
}

func (q inventoryCheck) current(ctx context.Context, c dynamic.Interface) bool {
	sources, err := listSources(ctx, c, q.Zone, q.ZoneUID)
	if err != nil || len(sources) == 0 || len(sources) != len(q.Sets) {
		return false
	}
	var revisions []string
	for _, s := range sources {
		revisions = append(revisions, s.UID+"/"+s.Version)
	}
	slices.Sort(revisions)
	return slices.Equal(revisions, q.Revisions)
}

func (im images) job(z api.DNSZone, q inventoryCheck, revisions []string) *batch.Job {
	q.ZoneUID = string(z.UID)
	q.Revisions = revisions
	raw, _ := json.Marshal(q)
	container := func(name, image string, args ...string) core.Container {
		return core.Container{Name: name, Image: image, Args: args,
			EnvFrom:         []core.EnvFromSource{{SecretRef: &core.SecretEnvSource{LocalObjectReference: core.LocalObjectReference{Name: z.Spec.Key}}}},
			SecurityContext: &core.SecurityContext{AllowPrivilegeEscalation: ptr.To(false), ReadOnlyRootFilesystem: ptr.To(true), Capabilities: &core.Capabilities{Drop: []core.Capability{"ALL"}}}}
	}
	verifier := func(stage string) core.Container {
		c := container(stage, im.verifier, stage)
		c.Env = []core.EnvVar{{Name: "DNS_INVENTORY", Value: strings.ReplaceAll(string(raw), "$", "$$")}}
		return c
	}
	pod := core.PodSpec{ServiceAccountName: "external-dns", RestartPolicy: core.RestartPolicyNever,
		SecurityContext: &core.PodSecurityContext{RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To(int64(65532)), SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault}},
		Containers:      []core.Container{verifier("verify")}}
	if len(q.Missing) == 0 && len(revisions) > 0 {
		pod.InitContainers = []core.Container{verifier("preflight"), container("external-dns", im.external, q.args()...)}
	}
	identity, _ := json.Marshal([]any{z.UID, z.Generation, revisions, pod})
	return &batch.Job{
		TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{
			Name: "external-dns", Namespace: q.Zone.Namespace(),
			Labels:      map[string]string{"dns.chomage.dev/zone": string(z.UID)},
			Annotations: map[string]string{"dns.chomage.dev/inventory": fmt.Sprintf("%x", sha256.Sum256(identity))},
		},
		Spec: batch.JobSpec{BackoffLimit: ptr.To(int32(0)), ActiveDeadlineSeconds: ptr.To(int64(180)), TTLSecondsAfterFinished: ptr.To(int32(180)), Template: core.PodTemplateSpec{Spec: pod}}}
}

// Kubernetes defaults Pod fields and injects the API token mount. Compare
// the execution inputs directly before trusting a successful Job.
func sameWorkload(got, want core.PodSpec) bool {
	if got.ServiceAccountName != want.ServiceAccountName || got.RestartPolicy != want.RestartPolicy || len(got.InitContainers) != len(want.InitContainers) || len(got.Containers) != len(want.Containers) {
		return false
	}
	expected := slices.Concat(want.InitContainers, want.Containers)
	for n, c := range slices.Concat(got.InitContainers, got.Containers) {
		w := expected[n]
		if c.Name != w.Name || c.Image != w.Image || len(c.Command) != 0 || !slices.Equal(c.Args, w.Args) || !reflect.DeepEqual(c.Env, w.Env) || !reflect.DeepEqual(c.EnvFrom, w.EnvFrom) {
			return false
		}
	}
	return true
}

var jobs = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}

func runJob(ctx context.Context, c dynamic.Interface, want *batch.Job, now time.Time, apply bool) (time.Time, error) {
	var zero time.Time
	api := c.Resource(jobs).Namespace(want.Namespace)
	obj, err := api.Get(ctx, want.Name, metav1.GetOptions{})
	if errors.IsNotFound(err) {
		if !apply {
			return zero, nil
		}
		data, err := runtime.DefaultUnstructuredConverter.ToUnstructured(want)
		if err != nil {
			return zero, err
		}
		_, err = api.Create(ctx, &unstructured.Unstructured{Object: data}, metav1.CreateOptions{})
		return zero, err
	}
	var job batch.Job
	if err != nil || runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &job) != nil || job.UID == "" || job.ResourceVersion == "" || job.Name != want.Name || job.Namespace != want.Namespace || job.Labels["dns.chomage.dev/zone"] != want.Labels["dns.chomage.dev/zone"] || job.Annotations["dns.chomage.dev/inventory"] == "" {
		return zero, errInventory
	}
	if job.DeletionTimestamp != nil {
		return zero, nil
	}
	for _, cond := range job.Status.Conditions {
		if cond.Status != core.ConditionTrue || (cond.Type != batch.JobComplete && cond.Type != batch.JobFailed) {
			continue
		}
		if cond.Type == batch.JobComplete && job.Status.CompletionTime != nil && !job.Status.CompletionTime.After(now) && job.Annotations["dns.chomage.dev/inventory"] == want.Annotations["dns.chomage.dev/inventory"] {
			if !sameWorkload(job.Spec.Template.Spec, want.Spec.Template.Spec) {
				return zero, errInventory
			}
			expiry := job.Status.CompletionTime.Add(time.Minute)
			if now.Before(expiry) {
				return expiry, nil
			}
		}
		if apply && (cond.Type == batch.JobComplete || now.After(cond.LastTransitionTime.Add(15*time.Second))) {
			return zero, api.Delete(ctx, job.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &job.UID, ResourceVersion: &job.ResourceVersion}, PropagationPolicy: ptr.To(metav1.DeletePropagationForeground)})
		}
	}
	return zero, nil
}

func desiredCheck(profile evidence.Zone, z api.DNSZone, i *inventory) (inventoryCheck, []string) {
	uid := string(z.UID)
	q := inventoryCheck{Zone: profile, ExplicitZoneID: z.Spec.ZoneID != ""}
	var revisions []string
	keys := map[plan.Key]bool{}
	for k, s := range i.Sources {
		if k.ZoneUID != uid {
			continue
		}
		keys[k] = true
		revisions = append(revisions, s.UID+"/"+s.Version)
		q.Sets = append(q.Sets, evidence.Set{Domain: k.Domain, Type: k.Type, Targets: plan.Targets(s.Active)})
	}
	for _, r := range i.records {
		selected := plan.SelectedZone(i.zones, r)
		if selected == nil || selected.UID != z.UID {
			continue
		}
		k := plan.Key{ZoneUID: uid, Domain: r.Spec.Domain, Type: r.Spec.Type}
		if keys[k] || (len(i.p.Sets[k]) == 0 && r.DeletionTimestamp == nil) {
			continue
		}
		keys[k] = true
		set := evidence.Set{Domain: k.Domain, Type: k.Type, Targets: plan.Targets(i.p.Sets[k])}
		q.Missing = append(q.Missing, set)
	}
	for _, sets := range [][]evidence.Set{q.Sets, q.Missing} {
		slices.SortFunc(sets, func(a, b evidence.Set) int { return strings.Compare(a.Domain+"/"+a.Type, b.Domain+"/"+b.Type) })
	}
	slices.Sort(revisions)
	return q, revisions
}

// Approval binds the named zone to one account. Credential rotation must
// never change the protected source namespace or the TXT owner.
func (d controller) publication(ctx context.Context, c dynamic.Interface, i *inventory, now time.Time, apply bool) error {
	candidates := map[string]plan.Binding{}
	live := map[string]api.DNSRecord{}
	for _, r := range i.records {
		live[string(r.UID)] = r
	}
	i.Snapshot = plan.Snapshot{Sources: map[plan.Key]plan.Source{}, Bindings: map[string]plan.Binding{}, Owned: map[plan.Key]plan.Observation{}, Recovery: map[plan.Key]bool{}, ValidUntil: now.Add(time.Minute)}
	for _, z := range i.zones {
		uid := string(z.UID)
		zoneID := z.Spec.ZoneID
		if zoneID == "" {
			zoneID = z.Spec.Domain
		}
		profile := evidence.Zone{Provider: z.Spec.Provider, InstallationID: d.installationID, AccountID: z.Name, ZoneID: zoneID, Domain: z.Spec.Domain}
		if strings.Contains(zoneID, "$") || profile.Validate() != nil || z.Status.ZoneID != "" && z.Status.ZoneID != zoneID || profile.Namespace() == d.namespace || profile.Namespace() == d.images.namespace {
			return errInventory
		}
		candidates[uid] = plan.Binding{Zone: profile, Generation: z.Generation, ValidUntil: i.ValidUntil}
	}
	for _, z := range i.zones {
		uid := string(z.UID)
		b := candidates[uid]
		if !plan.UniqueBinding(uid, i.p, candidates, now) || slices.ContainsFunc(i.zones, func(other api.DNSZone) bool {
			return other.UID != z.UID && other.Spec.Provider == z.Spec.Provider && (other.Spec.ZoneID != "" && other.Spec.ZoneID == z.Spec.ZoneID || other.Spec.Domain == z.Spec.Domain && (z.Spec.ZoneID == "" || other.Spec.ZoneID == ""))
		}) {
			i.MissingSources = true
			continue
		}
		sources, err := listSources(ctx, c, b.Zone, uid)
		if err != nil {
			i.MissingSources = true
			continue
		}
		for k, s := range sources {
			for _, m := range slices.Concat(s.Active, s.Retiring) {
				r, ok := live[m.UID]
				if !ok || r.Name != m.Name || r.Generation < m.Generation || !slices.Contains(r.Finalizers, finalizer) {
					return errSource
				}
			}
			i.Sources[k] = s
		}
		q, revisions := desiredCheck(b.Zone, z, i)
		if (z.DeletionTimestamp != nil || len(sources) > 0) && !slices.Contains(z.Finalizers, finalizer) {
			i.MissingSources = true
			continue
		}
		until, err := runJob(ctx, c, d.images.job(z, q, revisions), now, apply)
		if err != nil || until.IsZero() {
			if slices.Contains(z.Finalizers, finalizer) {
				i.MissingSources = true
			}
			continue
		}
		b.ValidUntil = until
		i.Bindings[uid] = b
		reconstructing := slices.ContainsFunc(q.Missing, func(s evidence.Set) bool { return len(s.Targets) > 0 })
		for _, set := range q.Sets {
			k := plan.Key{ZoneUID: uid, Domain: set.Domain, Type: set.Type}
			if reconstructing {
				i.Recovery[k] = true
				continue
			}
			s := sources[k]
			i.Owned[k] = plan.Observation{UID: s.UID, Version: s.Version, Targets: set.Targets}
		}
		for _, set := range q.Missing {
			k := plan.Key{ZoneUID: uid, Domain: set.Domain, Type: set.Type}
			if len(set.Targets) == 0 {
				i.Owned[k] = plan.Observation{Targets: []string{}}
			} else {
				i.Recovery[k] = true
			}
		}
	}
	return nil
}
