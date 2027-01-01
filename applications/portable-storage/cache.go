package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// A cache holder must not have write access to another node's live
// placement. Acknowledge local cleanup on the receiver's own ConfigMap.
type cacheResult struct {
	VolumeUID types.UID
	PoolUID   string
	Gone      bool
	At        int64
}

func cacheKey(v *volume, c copyInfo) string { return fmt.Sprintf("cache.%s.%d", v.Name, c.Epoch) }
func (s *server) reportCache(ctx context.Context, v *volume, c copyInfo, gone bool) error {
	api := s.client.Resource(capacities).Namespace(namespace)
	cm, err := api.Get(ctx, receiverName(s.node), meta.GetOptions{})
	if err != nil {
		return err
	}
	b, _ := json.Marshal(cacheResult{v.UID, c.UID, gone, time.Now().Unix()})
	data, _ := cm.Object["data"].(fields)
	if data == nil {
		data = fields{}
	}
	data[cacheKey(v, c)] = string(b)
	cm.Object["data"] = data
	_, err = api.Update(ctx, cm, meta.UpdateOptions{})
	return err
}
func (s store) cacheResults(ctx context.Context, v *volume) (bool, error) {
	x := &v.State
	blocked := false
	kept := make([]copyInfo, 0, len(x.Cache))
	for _, c := range x.Cache {
		cm, err := s.client.Resource(capacities).Namespace(namespace).Get(ctx, receiverName(c.Node), meta.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return false, err
		}
		var a cacheResult
		if cm != nil && json.Unmarshal([]byte(str(cm, "data", cacheKey(v, c))), &a) == nil && a.VolumeUID == v.UID && a.PoolUID == c.UID {
			if a.Gone {
				continue
			}
			blocked = true
		}
		kept = append(kept, c)
	}
	changed := blocked != x.EvictionBlocked
	x.EvictionBlocked = blocked
	if len(kept) != len(x.Cache) {
		x.Cache = kept
		x.NeedsRelease = true
		changed = true
	}
	if changed {
		return true, s.save(ctx, v)
	}
	return false, nil
}
