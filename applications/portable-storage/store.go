package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	poolpath "github.com/theking90000/chomage/packages/storagepool/reservation"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

type object = u.Unstructured
type fields = map[string]any
type store struct{ client dynamic.Interface }

const group = "storage.chomage.dev"

func res(g, r string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: g, Version: "v1", Resource: r}
}

var (
	volumes      = res(group, "portablevolumes")
	policies     = res(group, "portablestorageclasses")
	pools        = res(group, "storagepools")
	repositories = res("backup.chomage.dev", "backuprepositories")
	classes      = res("storage.k8s.io", "storageclasses")
	claims       = res("", "persistentvolumeclaims")
	pvs          = res("", "persistentvolumes")
	nodes        = res("", "nodes")
	pods         = res("", "pods")
	idPattern    = regexp.MustCompile("^pvc-[a-z0-9-]{1,45}$")
	digest       = regexp.MustCompile("^[0-9a-f]{64}$")
)

func (s store) get(ctx context.Context, r schema.GroupVersionResource, name string) (*object, error) {
	if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		return nil, errors.New("invalid object name")
	}
	return s.client.Resource(r).Get(ctx, name, meta.GetOptions{})
}
func str(o *object, p ...string) string { v, _, _ := u.NestedString(o.Object, p...); return v }
func ready(o *object) bool {
	if o.GetDeletionTimestamp() != nil {
		return false
	}
	c, _, _ := u.NestedSlice(o.Object, "status", "conditions")
	for _, v := range c {
		m, _ := v.(fields)
		if m["type"] == "Ready" && m["status"] == "True" && m["observedGeneration"] == o.GetGeneration() {
			return true
		}
	}
	return false
}

type policy struct {
	PoolSelector struct {
		MatchLabels map[string]string `json:"matchLabels"`
	} `json:"poolSelector"`
	Backup struct {
		Repository string `json:"repository"`
		Interval   string `json:"interval"`
		Retention  string `json:"retention"`
	} `json:"backup"`
	Cache struct {
		Retention string `json:"retention"`
	} `json:"cache"`
	Reattach string `json:"reattachPolicy"`
	Delay    string `json:"detachDelay"`
	Timeout  string `json:"failureTimeout"`
}

func seconds(d string) int64 {
	factor := int64(1)
	if strings.HasSuffix(d, "d") {
		d = strings.TrimSuffix(d, "d") + "h"
		factor = 24
	}
	t, _ := time.ParseDuration(d)
	return int64(t/time.Second) * factor
}

type spec struct {
	Class        string `json:"class"`
	Namespace    string `json:"namespace"`
	Claim        string `json:"claim"`
	UID          string `json:"uid"`
	Bytes        int64  `json:"bytes"`
	RepositoryID string `json:"repositoryID"`
	Policy       policy `json:"policy"`
}
type copyInfo struct {
	Node     string `json:"node"`
	Pool     string `json:"pool"`
	UID      string `json:"poolUID"`
	Epoch    int64  `json:"generation"`
	Snapshot string `json:"snapshot,omitempty"`
	Until    int64  `json:"until,omitempty"`
}
type reservation struct {
	Pod     string `json:"pod"`
	Expires int64  `json:"expires"`
}
type state struct {
	LastUnhealthy int64                  `json:"lastUnhealthy,omitempty"`
	FailureID     string                 `json:"failureID,omitempty"`
	StagePath     string                 `json:"stagePath,omitempty"`
	NeedsRelease  bool                   `json:"needsRelease,omitempty"`
	StalePods     map[string]reservation `json:"stalePods,omitempty"`
	Blockers      []string               `json:"recoveryBlockers,omitempty"`

	Conditions      []meta.Condition       `json:"conditions,omitempty"`
	Phase           string                 `json:"phase"`
	Placement       copyInfo               `json:"placement"`
	Reservations    map[string]reservation `json:"reservations,omitempty"`
	Staged          bool                   `json:"staged,omitempty"`
	Mounts          map[string]string      `json:"mounts,omitempty"`
	Idle            int64                  `json:"idleSince,omitempty"`
	Lost            int64                  `json:"unreachableSince,omitempty"`
	Backup          string                 `json:"lastBackup,omitempty"`
	Completed       int64                  `json:"completed,omitempty"`
	Cache           []copyInfo             `json:"cache,omitempty"`
	Quarantine      []copyInfo             `json:"quarantine,omitempty"`
	LastNode        string                 `json:"waitingForDetach,omitempty"`
	EvictionBlocked bool                   `json:"evictionBlocked,omitempty"`
	Receipt         *receipt               `json:"pendingResult,omitempty"`
	Reason          string                 `json:"reason,omitempty"`
}
type volume struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata"`
	Spec            spec  `json:"spec"`
	State           state `json:"status"`
}

func decode(o *object) (*volume, error) {
	var v volume
	b, err := o.MarshalJSON()
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	if !idPattern.MatchString(v.Name) || v.Name != "pvc-"+v.Spec.UID || v.Spec.Bytes <= 0 || !digest.MatchString(v.Spec.RepositoryID) {
		return nil, errors.New("invalid portable volume identity")
	}
	return &v, nil
}
func (s store) load(ctx context.Context, id string) (*volume, error) {
	if !idPattern.MatchString(id) {
		return nil, errors.New("invalid volume handle")
	}
	o, err := s.get(ctx, volumes, id)
	if err != nil {
		return nil, err
	}
	return decode(o)
}

// One resourceVersion protects the reservation, current writer and snapshot pointer.
// A stale callback must restart from observation, never replay a stale status.
func (s store) save(ctx context.Context, v *volume) error {
	x := &v.State
	condition := func(name string, ok bool) {
		value := meta.ConditionFalse
		if ok {
			value = meta.ConditionTrue
		}
		reason := x.Reason
		if reason == "" {
			reason = x.Phase
		}
		apimeta.SetStatusCondition(&x.Conditions, meta.Condition{Type: name, Status: value, Reason: reason, Message: "Volume phase is " + x.Phase})
	}
	condition("Ready", x.Phase == "Attached" && x.Lost == 0)
	condition("Recoverable", digest.MatchString(x.Backup))
	condition("PlacementUncertain", x.Lost != 0)
	condition("ReadyForRelocation", x.Phase == "Detached" && x.allows(""))
	condition("PreviousPodPresent", len(x.StalePods) > 0)
	condition("CacheEvictionBlocked", x.EvictionBlocked)
	condition("RecoveryBlocked", len(x.Blockers) > 0)
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	o := &object{}
	if err = o.UnmarshalJSON(b); err != nil {
		return err
	}
	api := s.client.Resource(volumes)
	if v.ResourceVersion == "" {
		_, err = api.Create(ctx, o, meta.CreateOptions{})
	} else {
		_, err = api.Update(ctx, o, meta.UpdateOptions{})
	}
	return err
}
func (s store) claim(ctx context.Context, ns, name string) (*volume, error) {
	pvc, err := s.client.Resource(claims).Namespace(ns).Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if pvc.GetDeletionTimestamp() != nil {
		return nil, errors.New("claim terminating")
	}
	uid := string(pvc.GetUID())
	id := "pvc-" + uid
	if pvName := str(pvc, "spec", "volumeName"); pvName != "" {
		pv, err := s.get(ctx, pvs, pvName)
		if err != nil {
			return nil, err
		}
		if str(pv, "spec", "csi", "driver") != driver {
			return nil, nil
		}
		if str(pv, "spec", "claimRef", "uid") != uid {
			return nil, errors.New("waiting for claim binding")
		}
		v, err := s.load(ctx, str(pv, "spec", "csi", "volumeHandle"))
		if err != nil {
			return nil, err
		}
		if v.Spec.UID != uid || v.Spec.Namespace != ns || v.Spec.Claim != name {
			return nil, errors.New("volume belongs to another claim")
		}
		return v, nil
	}
	class := str(pvc, "spec", "storageClassName")
	if class == "" {
		return nil, nil
	}
	sc, err := s.get(ctx, classes, class)
	if err != nil {
		return nil, err
	}
	if str(sc, "provisioner") != driver {
		return nil, nil
	}
	v, err := s.load(ctx, id)
	if !apierrors.IsNotFound(err) {
		return v, err
	}
	pc, err := s.get(ctx, policies, class)
	if err != nil {
		return nil, err
	}
	if !meta.IsControlledBy(sc, pc) || pc.GetDeletionTimestamp() != nil {
		return nil, errors.New("class conflict")
	}
	b, _ := json.Marshal(pc.Object["spec"])
	var p policy
	if err = json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	r, err := s.get(ctx, repositories, p.Backup.Repository)
	if err != nil {
		return nil, err
	}
	pin := str(r, "status", "repositoryID")
	if !ready(r) || !digest.MatchString(pin) {
		return nil, errors.New("repository unavailable")
	}
	q, err := resource.ParseQuantity(str(pvc, "spec", "resources", "requests", "storage"))
	if err != nil || q.Value() <= 0 {
		return nil, errors.New("invalid request")
	}
	return &volume{TypeMeta: meta.TypeMeta{APIVersion: group + "/v1", Kind: "PortableVolume"}, ObjectMeta: meta.ObjectMeta{Name: id, Finalizers: []string{driver + "/retain"}}, Spec: spec{class, ns, name, uid, q.Value(), pin, p}, State: state{Phase: "Detached"}}, nil
}

const bytesPrefix = driver + "/bytes-"

func pathKey(v *volume) string { return poolpath.Prefix(driver) + v.Name }

func relative(v *volume) string { return path.Join("portable", v.Spec.Namespace, v.Name) }
func reservedBytes(v *volume, uid string, now int64) int64 {
	return copyBytes(v, uid, now, true)
}
func copyBytes(v *volume, uid string, now int64, placement bool) int64 {
	count := int64(0)
	if placement {
		count++
	}
	reuse := false
	for _, c := range v.State.Quarantine {
		if c.UID == uid {
			count++
		}
	}
	for _, c := range v.State.Cache {
		if c.UID == uid {
			if placement && !reuse && reusable(v.State, c, now) {
				reuse = true
			} else {
				count++
			}
		}
	}
	if count > math.MaxInt64/v.Spec.Bytes {
		return math.MaxInt64
	}
	return count * v.Spec.Bytes
}
func eligible(p *object, v *volume, node string) bool {
	return eligibleAt(p, v, node, time.Now().Unix())
}
func eligibleAt(p *object, v *volume, node string, now int64) bool {
	ro, _, _ := u.NestedBool(p.Object, "spec", "readOnly")
	root := str(p, "status", "mountPath")
	if !ready(p) || ro || str(p, "spec", "machine") != node || p.GetUID() == "" || !strings.HasPrefix(root, "/var/mnt/") || path.Clean(root) != root {
		return false
	}
	for k, val := range v.Spec.Policy.PoolSelector.MatchLabels {
		if p.GetLabels()[k] != val {
			return false
		}
	}
	cap, err := resource.ParseQuantity(str(p, "status", "capacity"))
	if err != nil {
		return false
	}
	left := cap.Value()
	annotations := p.GetAnnotations()
	if poolpath.Conflict(annotations, pathKey(v), relative(v)) != "" {
		return false
	}
	for key, val := range annotations {
		if strings.HasPrefix(key, bytesPrefix) && key != bytesPrefix+v.Name {
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n < 0 || left < n {
				return false
			}
			left -= n
		}

	}
	return left >= reservedBytes(v, string(p.GetUID()), now)
}
func (s store) hold(ctx context.Context, v *volume) error {
	x := v.State.Placement
	p, err := s.get(ctx, pools, x.Pool)
	if err != nil {
		return err
	}
	if v.State.Phase != "Reserved" {
		_, err = existingRoot(p, v, x, x.Node)
		return err
	}
	if string(p.GetUID()) != x.UID || !eligible(p, v, x.Node) {
		return errors.New("pool changed or exhausted")
	}
	f := group + "/consumer-" + v.Name
	a := maps.Clone(p.GetAnnotations())
	if a == nil {
		a = map[string]string{}
	}
	k := pathKey(v)
	if a[k] == relative(v) && slices.Contains(p.GetFinalizers(), f) && a[bytesPrefix+v.Name] == fmt.Sprint(reservedBytes(v, x.UID, time.Now().Unix())) {
		return nil
	}
	a[k] = relative(v)
	a[bytesPrefix+v.Name] = fmt.Sprint(reservedBytes(v, x.UID, time.Now().Unix()))
	p.SetAnnotations(a)
	if !slices.Contains(p.GetFinalizers(), f) {
		p.SetFinalizers(append(p.GetFinalizers(), f))
	}
	_, err = s.client.Resource(pools).Update(ctx, p, meta.UpdateOptions{})
	return err
}
