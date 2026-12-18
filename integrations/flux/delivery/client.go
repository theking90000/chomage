package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type client struct {
	access   observe.Access
	config   intent.Config
	approval approval
}

func (k client) kubectl(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	path, name, err := k.access.KubernetesProfile()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "kubectl-1.37", append([]string{"--kubeconfig", path, "--context", name, "--request-timeout=12s"}, args...)...)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return nil, errors.New("kubectl-1.37 unavailable")
	}
	cmd.Env = []string{"LC_ALL=C", "KUBECONFIG=" + path, "HOME=/nonexistent"}
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			// Static classification only. Stderr may contain a manifest or secret.
			for _, status := range []string{"Forbidden", "NotFound", "Invalid", "Unauthorized", "AlreadyExists", "Conflict", "ServiceUnavailable", "timeout", "connection refused"} {
				if bytes.Contains(e.Stderr, []byte(status)) {
					return nil, fmt.Errorf("Kubernetes request failed (%s)", status)
				}
			}
		}
		return nil, errors.New("Kubernetes request failed")
	}
	if len(data) > 4<<20 {
		return nil, errors.New("unexpected Kubernetes response size")
	}
	return data, nil
}
func (k client) get(ctx context.Context, o kubernetes.Object) (map[string]any, error) {
	kind := strings.ToLower(o.Kind)
	if group, _, ok := strings.Cut(o.APIVersion, "/"); ok {
		kind += "." + group
	}
	args := []string{"get", kind, o.Metadata.Name, "--ignore-not-found", "--output=json"}
	if o.Kind == "Kustomization" || o.Kind == "GitRepository" || o.Kind == "HelmRepository" {
		args = append(args, "--show-managed-fields")
	}
	if o.Metadata.Namespace != "" {
		args = append(args, "--namespace", o.Metadata.Namespace)
	}
	b, err := k.kubectl(ctx, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("read %s %s, %w", o.Kind, o.Metadata.Name, err)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	var live map[string]any
	if json.Unmarshal(b, &live) != nil || live["kind"] != o.Kind || field(live, "metadata", "name") != o.Metadata.Name || field(live, "metadata", "namespace") != o.Metadata.Namespace {
		return nil, errors.New("unexpected response identity from Kubernetes")
	}
	if field(live, "metadata", "deletionTimestamp") != "" {
		return nil, fmt.Errorf("%s %s is terminating", o.Kind, o.Metadata.Name)
	}
	return live, nil
}
func child(m map[string]any, k string) map[string]any {
	v, _ := m[k].(map[string]any)
	return v
}
func field(m map[string]any, path ...string) string {
	for i, k := range path {
		if i == len(path)-1 {
			v, _ := m[k].(string)
			return v
		}
		m = child(m, k)
	}
	return ""
}
func (k client) checkUID(ctx context.Context) error {
	o := kubernetes.Resource("v1", "Namespace", "", "kube-system", nil)
	live, err := k.get(ctx, o)
	if err != nil || field(live, "metadata", "uid") != k.config.Cluster.Trust.SystemUID {
		return errors.New("cluster identity changed or unavailable")
	}
	return nil
}

// subset compares declared values while leaving API defaults and status alone.
// Lists (including RBAC rules) must match in full.
func subset(want, got any) bool {
	switch v := want.(type) {
	case map[string]any:
		actual, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for key, val := range v {
			if !subset(val, actual[key]) {
				return false
			}
		}
		return true
	case []any:
		actual, ok := got.([]any)
		if !ok || len(v) != len(actual) {
			return false
		}
		for i, val := range v {
			if !subset(val, actual[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(want, got)
	}
}

type action struct {
	object               kubernetes.Object
	create               bool
	uid, resourceVersion string
	patch                []kubernetes.Fields
}

// kubectl create owns fields as Update, whereas server-side apply claims
// them as Apply. A conditional patch preserves the existing field manager.
func ownsField(live map[string]any, key string) bool {
	managers, _ := child(live, "metadata")["managedFields"].([]any)
	owned := false
	for _, entry := range managers {
		e, _ := entry.(map[string]any)
		if _, ok := child(child(e, "fieldsV1"), "f:spec")["f:"+key]; !ok {
			continue
		}
		if e["manager"] != "chomage-bootstrap" || e["operation"] != "Update" {
			return false
		}
		owned = true
	}
	return owned
}

func inspect(o kubernetes.Object, live map[string]any) (*action, error) {
	if live == nil {
		return &action{object: o, create: true}, nil
	}
	if field(live, "metadata", "labels", flux.OwnerLabel) != flux.Owner || field(live, "metadata", "labels", flux.InstanceLabel) != o.Metadata.Labels[flux.InstanceLabel] {
		return nil, fmt.Errorf("refusing to adopt foreign %s %s", o.Kind, o.Metadata.Name)
	}
	b, err := json.Marshal(o)
	if err != nil {
		return nil, errors.New("cannot serialize binding")
	}
	var want map[string]any
	if err = json.Unmarshal(b, &want); err != nil {
		return nil, errors.New("invalid generated binding")
	}
	if o.Kind == "Kustomization" || o.Kind == "GitRepository" || o.Kind == "HelmRepository" {
		spec := child(live, "spec")
		// Prevent a live redirect, remote cluster, patches or extra credentials from
		// silently broadening the scope of an otherwise matching binding.
		for key, val := range spec {
			if _, known := child(want, "spec")[key]; known {
				continue
			}
			if key == "suspend" && val == false {
				continue
			}
			if key == "provider" && val == "generic" {
				continue
			}
			if key == "timeout" && val == "60s" {
				continue
			}
			if key == "force" && val == false {
				continue
			}
			if key == "wait" && val == false {
				continue
			}
			return nil, fmt.Errorf("unexpected field in %s, inspect the live binding", o.Kind)
		}
		for _, key := range []string{"ref", "sourceRef", "secretRef", "patches"} {
			if v, ok := child(want, "spec")[key]; ok && !reflect.DeepEqual(v, spec[key]) {
				return nil, fmt.Errorf("unexpected %s reference", o.Kind)
			}
		}
	}
	if o.Kind == "Secret" && !reflect.DeepEqual(want["data"], live["data"]) {
		return nil, errors.New("deploy identity differs, rotate it explicitly")
	}
	if o.Kind == "Role" && !reflect.DeepEqual(want["rules"], live["rules"]) {
		return nil, errors.New("unexpected RBAC rules, inspect before repair")
	}
	if o.Kind == "RoleBinding" && (!reflect.DeepEqual(want["subjects"], live["subjects"]) || !reflect.DeepEqual(want["roleRef"], live["roleRef"])) {
		return nil, errors.New("unexpected RBAC subjects or role, inspect before repair")
	}
	if subset(want, live) {
		return nil, nil
	}
	if slices.Contains([]string{"Secret", "Role", "RoleBinding", "ServiceAccount", "Namespace"}, o.Kind) {
		return nil, fmt.Errorf("protected %s drifted, inspect before repair", o.Kind)
	}
	a := &action{object: o, uid: field(live, "metadata", "uid"), resourceVersion: field(live, "metadata", "resourceVersion")}
	if a.uid == "" || a.resourceVersion == "" {
		return nil, errors.New("missing write preconditions")
	}
	a.patch = []kubernetes.Fields{
		{"op": "test", "path": "/metadata/uid", "value": a.uid},
		{"op": "test", "path": "/metadata/resourceVersion", "value": a.resourceVersion},
	}
	for _, key := range []string{"interval", "timeout"} {
		desired, ok := child(want, "spec")[key]
		if !ok || desired == child(live, "spec")[key] {
			continue
		}
		if !ownsField(live, key) {
			return nil, fmt.Errorf("cannot repair %s without exclusive field ownership", key)
		}
		a.patch = append(a.patch, kubernetes.Fields{"op": "replace", "path": "/spec/" + key, "value": desired})
		delete(child(want, "spec"), key)
	}
	if len(a.patch) == 2 || !subset(want, live) {
		return nil, errors.New("binding change outside the approved repair scope")
	}
	return a, nil
}

func (k client) inspectAll(ctx context.Context, objects []kubernetes.Object) ([]action, error) {
	var actions []action
	for _, o := range objects {
		live, err := k.get(ctx, o)
		if err != nil {
			return nil, err
		}
		a, err := inspect(o, live)
		if err != nil {
			return nil, err
		}
		if a != nil {
			actions = append(actions, *a)
		}
	}
	return actions, nil
}
func (k client) apply(ctx context.Context, a action) error {
	if err := k.approval.valid(k.config); err != nil {
		return err
	}
	if err := k.checkUID(ctx); err != nil {
		return err
	}
	live, err := k.get(ctx, a.object)
	if err != nil {
		return err
	}
	next, err := inspect(a.object, live)
	if err != nil {
		return err
	}
	if next == nil {
		return nil
	}
	if a.create != next.create || a.uid != next.uid || a.resourceVersion != next.resourceVersion {
		return errors.New("resource changed concurrently, rerun bootstrap")
	}
	payload, err := json.Marshal(a.object)
	if err != nil {
		return errors.New("invalid platform object")
	}
	args := []string{"create", "-f", "-", "--field-manager=chomage-bootstrap", "-o", "name"}
	if !a.create {
		payload, err = json.Marshal(next.patch)
		if err != nil {
			return errors.New("invalid patch")
		}
		group, _, _ := strings.Cut(a.object.APIVersion, "/")
		resource := strings.ToLower(a.object.Kind) + "." + group
		args = []string{"patch", resource, a.object.Metadata.Name, "--namespace", a.object.Metadata.Namespace, "--type=json", "--patch-file=/dev/stdin", "--field-manager=chomage-bootstrap", "-o", "name"}
	}
	if _, err = k.kubectl(ctx, payload, args...); err != nil {
		return fmt.Errorf("apply %s %s, %w", a.object.Kind, a.object.Metadata.Name, err)
	}
	actual, err := k.get(ctx, a.object)
	if err != nil {
		return err
	}
	remaining, err := inspect(a.object, actual)
	if err != nil {
		return err
	}
	if remaining != nil {
		return fmt.Errorf("unconfirmed %s write, inspect before retrying", a.object.Kind)
	}
	return nil
}
