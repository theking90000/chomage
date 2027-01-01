package main

import (
	"context"
	"errors"
	"fmt"
	"k8s.io/client-go/util/workqueue"
	"log"
	"reflect"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// A keyed queue coalesces repeated inventory events while a long transfer
// is in flight. Workers always re-read state before acting on a queued ID.
func startWorkers(ctx context.Context, n int, work func(context.Context, string)) *workqueue.Typed[string] {
	q := workqueue.NewTyped[string]()
	for range n {
		go func() {
			for {
				id, done := q.Get()
				if done {
					return
				}
				if ctx.Err() == nil {
					work(ctx, id)
				}
				q.Done(id)
			}
		}()
	}
	return q
}
func (s *server) run(ctx context.Context) {
	q := startWorkers(ctx, 4, func(ctx context.Context, id string) {
		v, err := s.load(ctx, id)
		if err == nil {
			if s.node == "" {
				if e := s.requestCredential(ctx, v); e != nil {
					log.Printf("credential %s: %v", id, e)
				}
				err = s.control(ctx, v, time.Now().Unix())
			} else {
				err = s.work(ctx, v, time.Now().Unix())
			}
		}
		if err != nil && !apierrors.IsConflict(err) && !apierrors.IsNotFound(err) {
			log.Printf("volume %s: %v", id, err)
		}
	})
	defer q.ShutDown()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		if s.node == "" {
			if err := s.syncClasses(ctx); err != nil {
				log.Printf("classes: %v", err)
			}
		} else if err := s.publishCapacity(ctx); err != nil {
			log.Printf("capacity: %v", err)
		}
		list, err := s.client.Resource(volumes).List(ctx, meta.ListOptions{})
		if err != nil {
			log.Printf("volume inventory: %v", err)
		} else {
			for i := range list.Items {
				o := &list.Items[i]
				if s.node != "" {
					v, e := decode(o)
					if e != nil {
						continue
					}
					if v.State.Placement.Node != s.node && !slices.ContainsFunc(v.State.Cache, func(c copyInfo) bool { return c.Node == s.node }) {
						continue
					}
				}
				q.Add(o.GetName())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (s store) syncClasses(ctx context.Context) error {
	l, err := s.client.Resource(policies).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	var errs []error
	for i := range l.Items {
		pc := &l.Items[i]
		if pc.GetDeletionTimestamp() != nil {
			continue
		}
		err := s.ensureClass(ctx, pc)
		reason := "Published"
		if err != nil {
			reason = "ClassUnavailable"
			errs = append(errs, err)
		}
		if str(pc, "status", "reason") != reason {
			pc.Object["status"] = fields{"reason": reason, "ready": err == nil}
			_, e := s.client.Resource(policies).UpdateStatus(ctx, pc, meta.UpdateOptions{})
			if e != nil {
				errs = append(errs, e)
			}
		}
	}
	return errors.Join(errs...)
}
func (s store) ensureClass(ctx context.Context, pc *object) error {
	name := pc.GetName()
	sc, err := s.get(ctx, classes, name)
	if apierrors.IsNotFound(err) {
		sc = &object{Object: fields{"apiVersion": "storage.k8s.io/v1", "kind": "StorageClass", "provisioner": driver, "parameters": fields{"class": name}, "reclaimPolicy": "Retain", "volumeBindingMode": "WaitForFirstConsumer"}}
		sc.SetName(name)
		yes := true
		sc.SetOwnerReferences([]meta.OwnerReference{{APIVersion: pc.GetAPIVersion(), Kind: pc.GetKind(), Name: name, UID: pc.GetUID(), Controller: &yes}})
		_, err = s.client.Resource(classes).Create(ctx, sc, meta.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if !meta.IsControlledBy(sc, pc) || str(sc, "provisioner") != driver || str(sc, "parameters", "class") != name || str(sc, "reclaimPolicy") != "Retain" || str(sc, "volumeBindingMode") != "WaitForFirstConsumer" {
		return fmt.Errorf("StorageClass %s conflict", name)
	}
	return nil
}
func (x *state) release() {
	// A new reservation may arrive before the next controller pass.
	if x.Phase == "Reserved" || x.Phase == "Attaching" {
		x.NeedsRelease = true
	}
	x.Phase = "Detached"
	x.Placement = copyInfo{Epoch: x.Placement.Epoch}
	x.Idle = 0
	x.Lost = 0
	x.LastUnhealthy = 0
	x.FailureID = ""
	x.StagePath = ""
	x.Staged = false
	x.Mounts = nil
	x.Reservations = nil
}

// A timeout permits a recovery check, never revocation by itself.
func (v *volume) observeHealth(healthy bool, now int64) bool {
	x := &v.State
	if healthy {
		x.Lost = 0
		x.LastUnhealthy = 0
		x.FailureID = ""
		if x.Reason == "WaitingForNodeOrVerifiedRecoveryPoint" {
			x.Reason = ""
		}
		return false
	}
	// Do not count controller downtime or an unobserved API outage.
	if x.Lost == 0 || now < x.LastUnhealthy || now-x.LastUnhealthy > 15 {
		x.Lost = now
	}
	x.LastUnhealthy = now
	p := v.Spec.Policy
	timeout := seconds(p.Timeout)
	newReservation := x.Phase == "Reserved" && x.Backup == ""
	if p.Reattach != "Optimistic" || timeout <= 0 || now-x.Lost < timeout || (!newReservation && !digest.MatchString(x.Backup)) {
		x.Reason = "WaitingForNodeOrVerifiedRecoveryPoint"
		return false
	}
	return true
}

func (x *state) revoke() {
	// Reserved has no published writer or generation directory to quarantine.
	if x.Phase == "Reserved" {
		x.release()
		x.Reason = "ReservationExpired"
		return
	}
	// This revokes authority in the API only. The previous host can still write
	// its own disk. Never treat its contents as a cache, even on reconnection.
	x.Quarantine = append(x.Quarantine, x.Placement)
	if x.StalePods == nil {
		x.StalePods = map[string]reservation{}
	}
	for id, r := range x.Reservations {
		x.StalePods[id] = r
	}
	x.Blockers = []string{"CheckingPreviousPlacement"}
	x.release()
	x.Reason = "OptimisticRecovery"
}
func nodeReady(n *object) bool {
	if n == nil || n.GetDeletionTimestamp() != nil {
		return false
	}
	c, _, _ := u.NestedSlice(n.Object, "status", "conditions")
	for _, m := range c {
		a, _ := m.(fields)
		if a["type"] == "Ready" {
			return a["status"] == "True"
		}
	}
	return false
}
func (s store) control(ctx context.Context, v *volume, now int64) error {
	x := &v.State
	if x.Receipt != nil {
		return s.publishReceipt(ctx, v)
	}
	if len(x.Quarantine) > 0 {
		changed, err := s.recoverPlacement(ctx, v)
		if err != nil {
			return err
		}
		if changed {
			return s.save(ctx, v)
		}
	}
	if x.Phase == "Detached" && x.LastNode != "" {
		pending, err := s.hasAttachment(ctx, v.Name, x.LastNode)
		if err != nil {
			return err
		}
		if pending {
			return nil
		}
		x.LastNode = ""
		return s.save(ctx, v)
	}
	if x.Phase == "Detached" || x.NeedsRelease {
		if err := s.releaseUnused(ctx, v); err != nil {
			return err
		}
		if x.NeedsRelease {
			x.NeedsRelease = false
			return s.save(ctx, v)
		}
		if x.Phase == "Detached" {
			return nil
		}
	}
	changed := false
	for id, r := range x.Reservations {
		p, err := s.client.Resource(pods).Namespace(v.Spec.Namespace).Get(ctx, r.Pod, meta.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		if p == nil || string(p.GetUID()) != id || str(p, "status", "phase") == "Failed" || str(p, "status", "phase") == "Succeeded" || str(p, "spec", "nodeName") == "" && now >= r.Expires {
			delete(x.Reservations, id)
			changed = true
		}
	}
	old := *x
	if err := s.advance(ctx, v, now); err != nil {
		return err
	}
	if changed || !reflect.DeepEqual(old, *x) {
		return s.save(ctx, v)
	}
	return nil
}

// Decide the next placement state. The caller commits it together with
// reservation changes using the version read at the start of this pass.
func (s store) advance(ctx context.Context, v *volume, now int64) error {
	x := &v.State
	if x.Phase == "Reserved" && len(x.Reservations) == 0 {
		x.release()
		x.Reason = ""
		return nil
	}
	// Attaching has never returned a successful publish context. A stale
	// worker cannot commit its result after this versioned release.
	if x.Phase == "Attaching" && x.unused() {
		if x.Backup != "" {
			x.Cache = append(x.Cache, x.Placement)
		}
		x.LastNode = x.Placement.Node
		x.release()
		x.Reason = "PreparationCancelled"
		return nil
	}
	n, err := s.get(ctx, nodes, x.Placement.Node)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	id := failureID(n)
	if x.FailureID != id {
		x.Lost = 0
	}
	recoverable := v.observeHealth(nodeReady(n), now)
	if x.Lost != 0 {
		x.FailureID = id
	}
	if recoverable {
		// Only a brand new reservation has no prior data to restore.
		if x.Backup != "" {
			if err := s.checkRecoveryPoint(ctx, v); err != nil {
				x.Reason = "WaitingForNodeOrVerifiedRecoveryPoint"
				return nil
			}
			// A full snapshot read can outlast the outage.
			current, err := s.get(ctx, nodes, x.Placement.Node)
			if err != nil && !apierrors.IsNotFound(err) {
				return err
			}
			if nodeReady(current) || failureID(current) != id {
				return errors.New("node changed during snapshot verification")
			}
		}
		x.revoke()
		return nil
	}
	// Wait for removal even if a publish or detach reply was lost.
	if x.Lost != 0 || !x.unused() || (x.Phase != "Attached" && x.Phase != "Idle") {
		return nil
	}
	pending, err := s.hasAttachment(ctx, v.Name, x.Placement.Node)
	if err != nil || pending {
		return err
	}
	if x.Phase == "Attached" {
		x.Phase = "Idle"
		x.Idle = now
	}
	if now-x.Idle >= seconds(v.Spec.Policy.Delay) {
		x.Phase = "Detaching"
	}
	return nil
}

// A pool may be unmounted only when neither active nor retained data needs it.
// Check the volume version after reading the pool to avoid racing a new hold.
func (s store) releaseUnused(ctx context.Context, v *volume) error {
	l, err := s.client.Resource(pools).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	for i := range l.Items {
		p := &l.Items[i]
		key := group + "/consumer-" + v.Name
		if !slices.Contains(p.GetFinalizers(), key) {
			continue
		}
		uid := string(p.GetUID())
		n := v.poolBytes(uid, v.State.Placement.UID, time.Now().Unix())
		a := p.GetAnnotations()
		if n > 0 && (a[pathKey(v)] != relative(v) || a[bytesPrefix+v.Name] == fmt.Sprint(n)) {
			continue
		}
		latest, err := s.load(ctx, v.Name)
		if err != nil {
			return err
		}
		if latest.ResourceVersion != v.ResourceVersion {
			return nil
		}
		if n > 0 {
			a[bytesPrefix+v.Name] = fmt.Sprint(n)
		} else {
			delete(a, bytesPrefix+v.Name)
			delete(a, generationPrefix+v.Name)
			delete(a, pathKey(v))
			p.SetFinalizers(slices.DeleteFunc(p.GetFinalizers(), func(f string) bool { return f == key }))
		}
		p.SetAnnotations(a)
		if _, err = s.client.Resource(pools).Update(ctx, p, meta.UpdateOptions{}); err != nil {
			return err
		}
	}
	return nil
}

func (x *state) unused() bool {
	return !x.Staged && len(x.Mounts) == 0 && len(x.Reservations) == 0
}
func (s store) hasAttachment(ctx context.Context, name, node string) (bool, error) {
	list, err := s.client.Resource(res("storage.k8s.io", "volumeattachments")).List(ctx, meta.ListOptions{})
	if err != nil {
		return false, err
	}
	for i := range list.Items {
		a := &list.Items[i]
		if str(a, "spec", "attacher") == driver && str(a, "spec", "source", "persistentVolumeName") == name && str(a, "spec", "nodeName") == node {
			return true, nil
		}
	}
	return false, nil
}

// A changed Ready transition identifies a different outage even if both
// samples are NotReady. A deleted node is a separate observation.
func failureID(n *object) string {
	if n == nil {
		return "missing"
	}
	conditions, _, _ := u.NestedSlice(n.Object, "status", "conditions")
	for _, raw := range conditions {
		c, _ := raw.(fields)
		if c["type"] == "Ready" {
			return fmt.Sprint(n.GetUID(), "/", c["status"], "/", c["lastTransitionTime"])
		}
	}
	return string(n.GetUID()) + "/unknown"
}

// Revoke only the exact old CSI generation. Never force-delete a workload
// or remove Kubernetes finalizers. A stale Pod may recreate its attachment.
func (s store) recoverPlacement(ctx context.Context, v *volume) (bool, error) {
	x := &v.State
	var blockers []string
	changed := false
	for id, r := range x.StalePods {
		p, err := s.client.Resource(pods).Namespace(v.Spec.Namespace).Get(ctx, r.Pod, meta.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return false, err
		}
		if p == nil || string(p.GetUID()) != id || str(p, "status", "phase") == "Failed" || str(p, "status", "phase") == "Succeeded" {
			delete(x.StalePods, id)
			changed = true
			continue
		}
		// Optimistic explicitly accepts a disconnected writer. Retain the
		// Pod UID for diagnostics, without requiring forced Pod deletion.
	}
	api := s.client.Resource(res("storage.k8s.io", "volumeattachments"))
	list, err := api.List(ctx, meta.ListOptions{})
	if err != nil {
		return false, err
	}
	for i := range list.Items {
		a := &list.Items[i]
		if str(a, "spec", "attacher") != driver || str(a, "spec", "source", "persistentVolumeName") != v.Name {
			continue
		}
		node := str(a, "spec", "nodeName")
		if node == x.Placement.Node {
			continue
		}
		if !slices.ContainsFunc(x.Quarantine, func(old copyInfo) bool { return old.Node == node }) {
			continue
		}
		blockers = append(blockers, "VolumeAttachment/"+a.GetName())
		for _, old := range x.Quarantine {
			if old.Node != node || str(a, "status", "attachmentMetadata", "generation") != fmt.Sprint(old.Epoch) {
				continue
			}
			if a.GetDeletionTimestamp() == nil {
				uid, rv := a.GetUID(), a.GetResourceVersion()
				if err = api.Delete(ctx, a.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil && !apierrors.IsNotFound(err) {
					return false, err
				}
			}
			break
		}
	}
	slices.Sort(blockers)
	if !slices.Equal(x.Blockers, blockers) {
		x.Blockers = blockers
		changed = true
	}
	return changed, nil
}
