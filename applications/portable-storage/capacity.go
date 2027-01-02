package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const namespace = "chomage-portable"

var capacities = res("", "configmaps")

type sample struct {
	Device                uint64
	Free, Total, Observed int64
}

// st_dev groups bind mounts of one filesystem on a node, including Talos
// system pools. A missing mount must not report the underlying host disk.
func (s *server) publishCapacity(ctx context.Context) error {
	l, err := s.client.Resource(pools).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	data := map[string]sample{}
	for i := range l.Items {
		p := &l.Items[i]
		if str(p, "spec", "machine") != s.node || !ready(p) {
			continue
		}
		root := str(p, "status", "mountPath")
		if root != "/var/mnt/"+p.GetName() {
			continue
		}
		if ok, e := mounted(root); e != nil || !ok {
			continue
		}
		var st unix.Stat_t
		var fs unix.Statfs_t
		if unix.Stat(root, &st) != nil || unix.Statfs(root, &fs) != nil {
			continue
		}
		data[string(p.GetUID())] = sample{uint64(st.Dev), int64(fs.Bavail) * fs.Bsize, int64(fs.Blocks) * fs.Bsize, time.Now().Unix()}
	}
	// Merge just this node's key. Other nodes can publish concurrently.
	// An empty report immediately withdraws the last missing mount.
	return s.reportCapacity(ctx, data)
}

func (s *server) reportCapacity(ctx context.Context, data map[string]sample) error {
	report, _ := json.Marshal(data)
	patch, _ := json.Marshal(fields{"data": fields{s.node: string(report)}})
	_, err := s.client.Resource(capacities).Namespace(namespace).Patch(ctx, "capacity", types.MergePatchType, patch, meta.PatchOptions{})
	return err
}

type budget struct {
	samples map[string]sample
	held    []*volume
}

func (s store) capacitySamples(ctx context.Context, now int64) (map[string]sample, error) {
	cm, err := s.client.Resource(capacities).Namespace(namespace).Get(ctx, "capacity", meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	samples := map[string]sample{}
	data, _ := cm.Object["data"].(fields)
	for node, raw := range data {
		var report map[string]sample
		encoded, _ := raw.(string)
		if json.Unmarshal([]byte(encoded), &report) != nil {
			continue
		}
		for uid, m := range report {
			if m.Observed <= now && now-m.Observed <= 30 && m.Free >= 0 && m.Total > 0 {
				samples[node+"/"+uid] = m
			}
		}
	}
	return samples, nil
}

func (s store) inventory(ctx context.Context, now int64) (*budget, error) {
	samples, err := s.capacitySamples(ctx, now)
	if err != nil {
		return nil, err
	}
	b := &budget{samples: samples}
	vs, err := s.client.Resource(volumes).List(ctx, meta.ListOptions{})
	if err != nil {
		return nil, err
	}
	for i := range vs.Items {
		v, e := decode(&vs.Items[i])
		if e != nil {
			return nil, e
		}
		b.held = append(b.held, v)
	}
	return b, nil
}

func reusable(x state, c copyInfo, now int64) bool {
	return c.Snapshot != "" && c.Snapshot == x.Backup && c.Until > now
}

// Pool holds and filesystem admission count the same physical copies.
// A rename reuses one existing generation. Only pending writes need free
// blocks because all other data is already reflected in statfs.
func (v *volume) demand(target string, includes func(string) bool, now int64) (total, pending int64) {
	x := v.State
	var count int64
	for _, c := range x.Quarantine {
		if includes(c.UID) {
			count++
		}
	}
	reuse := false
	for _, c := range x.Cache {
		if includes(c.UID) {
			count++
		}
		if c.UID == target && reusable(x, c, now) {
			reuse = true
		}
	}
	if target != "" && includes(target) && !reuse {
		count++
		switch x.Phase {
		case "Detached", "Reserved", "Attaching":
			pending = v.Spec.Bytes
		}
	}
	if count > math.MaxInt64/v.Spec.Bytes {
		return math.MaxInt64, pending
	}
	return count * v.Spec.Bytes, pending
}

func (v *volume) poolBytes(uid, target string, now int64) int64 {
	total, _ := v.demand(target, func(id string) bool { return id == uid }, now)
	return total
}

func (b *budget) fits(node, uid string, requests []*volume, targets []copyInfo, now int64) bool {
	disk, ok := b.samples[node+"/"+uid]
	if !ok {
		return false
	}
	free, total := disk.Free, disk.Total
	same := func(pool string) bool {
		m, ok := b.samples[node+"/"+pool]
		return ok && m.Device == disk.Device
	}
	for key, m := range b.samples {
		if strings.HasPrefix(key, node+"/") && m.Device == disk.Device {
			free = min(free, m.Free)
			total = min(total, m.Total)
		}
	}
	charge := func(v *volume, target copyInfo) bool {
		used, pending := v.demand(target.UID, same, now)
		total -= used
		free -= pending
		return free >= 0 && total >= 0
	}
	replaced := map[string]bool{}
	for i, t := range targets {
		v := requests[i]
		replaced[v.Name] = true
		if !charge(v, t) {
			return false
		}
	}
	for _, v := range b.held {
		if !replaced[v.Name] && !charge(v, v.State.Placement) {
			return false
		}
	}
	return true
}

// Each reservation is visible before this fresh, consistent list. Concurrent
// cycles cannot both pass a shared filesystem's limit on stale plans.
func (s store) checkCapacity(ctx context.Context, node string, check []string) error {
	if len(check) == 0 {
		return nil
	}
	now := time.Now().Unix()
	b, err := s.inventory(ctx, now)
	if err != nil {
		return err
	}
	for _, uid := range check {
		if !b.fits(node, uid, nil, nil, now) {
			return fmt.Errorf("capacity unavailable on %s", node)
		}
	}
	return nil
}
