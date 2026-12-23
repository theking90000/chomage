package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	createSpace      = "create restricted namespace"
	stageSecret      = "project immutable Secret"
	stopPod          = "stop previous consumer"
	createPod        = "create gated consumer"
	activatePod      = "release scheduling gate"
	retireSecret     = "remove obsolete Secret"
	waitForExit      = "waiting for graceful Pod deletion"
	waitForReadiness = "waiting for the consumer to acknowledge the selected revision"
)

// Compare only observed facts. A new Secret can be staged alongside the
// current one. Only the exact replacement Pod can acknowledge consumption.
func (s credentialState) difference(b consumer) (string, action) {
	if s.terminating {
		return waitForExit, action{}
	}
	if b.Key != "" {
		if s.namespaceUID == "" {
			return createSpace, action{}
		}
		if s.secrets[b.secretName()].uid == "" {
			// Never recreate a mount under an already scheduled Pod.
			if s.active == b {
				return stopPod, s.pod
			}
			return stageSecret, action{}
		}
		if s.pod.uid == "" {
			return createPod, action{}
		}
		if s.active != b || s.failed {
			return stopPod, s.pod
		}
		if s.gated {
			return activatePod, s.pod
		}
		if !s.ready {
			return waitForReadiness, action{}
		}
	} else if s.pod.uid != "" {
		return stopPod, s.pod
	}
	for _, name := range slices.Sorted(maps.Keys(s.secrets)) {
		if b.Key == "" || name != b.secretName() {
			return retireSecret, s.secrets[name]
		}
	}
	return "", action{}
}

// Probe registration with an empty Secret. Never place credential data in
// a dry run, an approval question or a diagnostic.
func (k client) credentialGuard(ctx context.Context, ns string) error {
	for _, o := range flux.Owned(k.config, flux.CredentialPolicies(k.config.Cluster.Trust.SystemUID)) {
		live, err := k.stable(ctx, o)
		if err != nil {
			return err
		}
		if change, err := inspect(o, live); err != nil || change != nil {
			return errConsumer
		}
	}
	probe := kubernetes.Resource("v1", "Secret", ns, "payload-check", kubernetes.Fields{"type": "Opaque", "immutable": true})
	allow, _ := json.Marshal(probe)
	probe.Fields["immutable"] = false
	deny, _ := json.Marshal(probe)
	return k.verifyAdmission(ctx, "POST", collection(probe)+"?dryRun=All&fieldManager="+manager, allow, deny, apierrors.IsForbidden)
}

func (k client) project(ctx context.Context, b consumer, create bool) error {
	if err := k.projectOpaque(b.Key, k.config.KeyDeliveries[b.Key], func(data []byte) error {
		o := k.payload(b, data)
		if create {
			return k.applyOnce(ctx, action{object: o, create: true})
		}
		got, err := k.stable(ctx, o)
		if err != nil {
			return err
		}
		if change, err := inspect(o, got); err != nil || change != nil {
			return errProjection
		}
		return nil
	}); err != nil {
		// Admission errors can echo input.
		return errProjection
	}
	return nil
}

func (k client) reconcileCredentials(ctx context.Context, planOnly bool, out *Result) error {
	if k.projectOpaque == nil && len(k.config.KeyDeliveries) > 0 {
		return errProjection
	}
	names, err := k.credentialNames(ctx)
	if err != nil {
		return err
	}
	// Check requested consumers before removing any previous Key.
	for _, name := range slices.Sorted(maps.Keys(k.config.KeyDeliveries)) {
		if err := k.reconcileKey(ctx, name, planOnly, out); err != nil {
			return fmt.Errorf("Key/%s, %w", name, err)
		}
	}
	for _, name := range names {
		if _, wanted := k.config.KeyDeliveries[name]; wanted {
			continue
		}
		if err := k.reconcileKey(ctx, name, planOnly, out); err != nil {
			return fmt.Errorf("Key/%s, %w", name, err)
		}
	}
	return nil
}

func (k client) reconcileKey(ctx context.Context, name string, planOnly bool, out *Result) error {
	space := k.credentialSpace(name)
	pending := func(reason string) error {
		out.Pending = strings.TrimPrefix(out.Pending+". Key/"+name+" "+reason+", rerun chomage", ". ")
		return nil
	}
	target, err := k.selectedConsumer(ctx, name)
	if errors.Is(err, errConsumerPending) || errors.Is(err, errPendingRegistry) {
		return pending(err.Error())
	}
	if err != nil {
		return err
	}
	if target.Key != "" {
		out.Credentials = append(out.Credentials, CredentialStatus{consumer: target, Namespace: space.Metadata.Name})
	}
	approved := false
	for {
		s, err := k.observeCredential(ctx, space)
		if err != nil {
			return err
		}
		op, a := s.difference(target)
		if target.Key != "" && s.secrets[target.secretName()].uid != "" {
			if err := k.project(ctx, target, false); err != nil {
				return err
			}
			out.Credentials[len(out.Credentials)-1].Ready = s.active == target && s.ready
		}
		switch op {
		case "":
			return nil
		case waitForExit, waitForReadiness:
			return pending(op)
		}
		description := op + " for Key/" + name
		if a.uid != "" {
			description += " (" + key(a.object) + ")"
		}
		if target.Key != "" {
			description += " · deliver " + target.describe()
		}
		if op == stopPod {
			description += " · stop " + s.active.describe()
		}
		out.Proposed = append(out.Proposed, description)
		if planOnly {
			return nil
		}
		if !approved && target.Key != "" && op != retireSecret {
			if k.approve == nil {
				return errors.New("interactive approval required for credential delivery")
			}
			question := "Deliver " + target.describe() + "?"
			if s.active.Key != "" && (s.active != target || op == stopPod) {
				question = "Stop " + s.active.describe() + "\n" + question
			}
			if err := k.approve(ctx, question); err != nil {
				return err
			}
			approved = true
		}
		if err := k.checkSource(ctx); err != nil {
			return err
		}
		if op == stageSecret || op == createPod || op == activatePod {
			if err := k.credentialGuard(ctx, space.Metadata.Name); err != nil {
				return err
			}
		}
		current, err := k.observeCredential(ctx, space)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(s, current) {
			return errConcurrent
		}
		fresh, err := k.selectedConsumer(ctx, name)
		if err != nil || fresh != target {
			return errConcurrent
		}
		if op == retireSecret {
			ok, err := k.replacementConsumed(ctx, a.object)
			if err != nil {
				return err
			}
			if !ok {
				return pending("retaining the previous Secret until the replacement consumer acknowledges its Key")
			}
		}
		if op == activatePod {
			if err := k.exclusiveConsumer(ctx, target); err != nil {
				return err
			}
		}
		if err := k.checkDispatch(ctx); err != nil {
			return err
		}
		switch op {
		case createSpace:
			err = k.applyOnce(ctx, action{object: space, create: true})
		case stageSecret:
			err = k.project(ctx, target, true)
		case stopPod:
			if err := k.requestWithdrawal(ctx, a); err != nil {
				return err
			}
			out.Applied = append(out.Applied, "requested graceful deletion of "+key(a.object))
			return pending(waitForExit)
		case createPod:
			err = k.applyOnce(ctx, action{object: k.consumerPod(target, true), create: true})
		case activatePod:
			a.object = k.consumerPod(target, false)
			a.patch = append(a.patch, kubernetes.Fields{"op": "remove", "path": "/spec/schedulingGates"})
			err = k.write(ctx, a)
		case retireSecret:
			if err = k.withdraw(ctx, a); err != nil {
				return errors.New("unconfirmed Secret withdrawal, rerun bootstrap")
			}
		}
		if err != nil {
			return err
		}
		out.Applied = append(out.Applied, "verified "+description)
	}
}
