package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const namespace = "chomage-portable"

var capacities = res("", "configmaps")

type sample struct {
	Device                uint64
	Free, Total, Observed int64
}

// st_dev groups bind mounts of one filesystem on a node, including Talos
// system pools. A missing mount must not report the underlying host disk.
func (s *server) publishCapacity(ctx context.Context, name string) error {
	l, err := s.client.Resource(pools).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	data := map[string]string{}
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
		b, _ := json.Marshal(sample{uint64(st.Dev), int64(fs.Bavail) * fs.Bsize, int64(fs.Blocks) * fs.Bsize, time.Now().Unix()})
		data[string(p.GetUID())] = string(b)
	}
	api := s.client.Resource(capacities).Namespace(namespace)
	cm, err := api.Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	// Preserve recent cleanup receipts until the controller sees them.
	old, _ := cm.Object["data"].(fields)
	for key, value := range old {
		if !strings.HasPrefix(key, "cache.") {
			continue
		}
		raw, _ := value.(string)
		var ack cacheResult
		if json.Unmarshal([]byte(raw), &ack) == nil && time.Now().Unix()-ack.At < 600 {
			data[key] = raw
		}
	}
	cm.Object["data"] = stringFields(data)
	_, err = api.Update(ctx, cm, meta.UpdateOptions{})
	return err
}
func stringFields(data map[string]string) fields {
	out := fields{}
	for k, v := range data {
		out[k] = v
	}
	return out
}

type budget struct {
	samples map[string]sample
	held    []*volume
}

func (s store) inventory(ctx context.Context, now int64) (*budget, error) {
	list, err := s.client.Resource(capacities).Namespace(namespace).List(ctx, meta.ListOptions{LabelSelector: driver + "/capacity=true"})
	if err != nil {
		return nil, err
	}
	b := &budget{samples: map[string]sample{}}
	for i := range list.Items {
		cm := &list.Items[i]
		data, _ := cm.Object["data"].(fields)
		for uid, value := range data {
			raw, _ := value.(string)
			var m sample
			if json.Unmarshal([]byte(raw), &m) == nil && m.Observed <= now && now-m.Observed <= 30 && m.Free >= 0 && m.Total > 0 {
				// A node may report only its own pool UIDs.
				mNode := cm.GetAnnotations()[driver+"/node"]
				if mNode == "" || cm.GetName() != receiverName(mNode) {
					continue
				}
				b.samples[mNode+"/"+uid] = m
			}
		}
	}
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

// Account for every physical generation separately. Free blocks already
// exclude existing data. Subtract pending writes from free space and all
// generations from nominal capacity. Count an exact cache rename once.
func (b *budget) fits(node, uid string, requests []*volume, targets []copyInfo, now int64) bool {
	disk, ok := b.samples[node+"/"+uid]
	if !ok {
		return false
	}
	free, total := disk.Free, disk.Total
	same := func(c copyInfo) bool {
		if c.Node != node || c.UID == "" {
			return false
		}
		m, ok := b.samples[node+"/"+c.UID]
		return ok && m.Device == disk.Device
	}
	for key, m := range b.samples {
		if strings.HasPrefix(key, node+"/") && m.Device == disk.Device {
			free = min(free, m.Free)
			total = min(total, m.Total)
		}
	}
	charge := func(v *volume, target copyInfo) bool {
		x := v.State
		reuse := false
		for _, c := range x.Quarantine {
			if same(c) {
				total -= v.Spec.Bytes
				if total < 0 {
					return false
				}
			}
		}
		for _, c := range x.Cache {
			if !same(c) {
				continue
			}
			total -= v.Spec.Bytes
			if total < 0 {
				return false
			}
			if c.UID == target.UID && reusable(x, c, now) {
				reuse = true
			}
		}
		if same(target) && !reuse {
			total -= v.Spec.Bytes
			if x.Phase == "Detached" || x.Phase == "Reserved" || x.Phase == "Attaching" {
				free -= v.Spec.Bytes
			}
		}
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
