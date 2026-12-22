package controllers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

const (
	helmCRD        = "CustomResourceDefinition/helmreleases.helm.toolkit.fluxcd.io"
	helmSA         = "ServiceAccount/helm-controller"
	helmCRB        = "ClusterRoleBinding/crd-controller-flux-system"
	adminCRB       = "ClusterRoleBinding/cluster-reconciler-flux-system"
	helmDeployment = "Deployment/helm-controller"
)

type enrollment struct {
	base  map[string]object
	steps []object
	git   map[string]object
}

// Compare the two separately pinned and restricted exports. The only
// differences allowed on existing objects are the release annotation and
// exactly one extra Helm subject on each of the two shared bindings.
func derive(c instance.Config, base, target []object) (enrollment, error) {
	e := enrollment{base: map[string]object{}}
	for _, doc := range base {
		e.base[id(doc)] = doc
	}
	next := map[string]object{}
	var schemas []object
	for _, doc := range target {
		if imageCRD(doc) {
			schemas = append(schemas, doc)
			continue
		}
		next[id(doc)] = doc
	}
	if len(e.base) != 22 || len(next) != 25 || len(e.base) != len(base) || len(next)+len(schemas) != len(target) {
		return e, errExport
	}
	for _, key := range []string{helmCRD, helmSA, helmCRB, adminCRB, helmDeployment} {
		if next[key] == nil || (e.base[key] != nil) != (key == helmCRB || key == adminCRB) {
			return e, errExport
		}
		e.steps = append(e.steps, next[key])
	}
	e.steps = append(e.steps, schemas...)
	for key, prev := range e.base {
		doc := next[key]
		if child(doc, "metadata", "annotations")[exportAnnotation] != "sha256:"+helmHash {
			return e, errExport
		}
		normalized := maps.Clone(doc)
		meta := maps.Clone(child(doc, "metadata"))
		annotations := maps.Clone(child(meta, "annotations"))
		annotations[exportAnnotation] = "sha256:" + baseHash
		meta["annotations"], normalized["metadata"] = annotations, meta
		if key == helmCRB || key == adminCRB {
			subjects := array(doc, "subjects")
			if len(subjects) != 1+len(array(prev, "subjects")) {
				return e, errExport
			}
			normalized["subjects"] = slices.DeleteFunc(slices.Clone(subjects), func(x any) bool {
				return reflect.DeepEqual(x, object{"kind": "ServiceAccount", "namespace": namespace, "name": "helm-controller"})
			})
		}
		if !reflect.DeepEqual(prev, normalized) {
			return e, errExport
		}
	}
	var err error
	e.git, err = expectedGit(c)
	return e, err
}

func describeEnrollment(o object) string {
	switch id(o) {
	case helmCRB, adminCRB:
		return "add ServiceAccount flux-system/helm-controller to " + id(o) + " granting " + field(child(o, "roleRef"), "name")
	case helmDeployment:
		return describe(o) + " running as flux-system/helm-controller with cluster-admin"
	default:
		return describe(o)
	}
}

func ownsGrant(o object) bool {
	owned := false
	for _, entry := range array(child(o, "metadata"), "managedFields") {
		e, _ := entry.(object)
		fields := child(e, "fieldsV1")
		annotation := child(fields, "f:metadata", "f:annotations")["f:"+exportAnnotation]
		if fields["f:subjects"] == nil && annotation == nil {
			continue
		}
		if e["manager"] != manager || e["operation"] != "Update" || e["apiVersion"] != o["apiVersion"] ||
			e["fieldsType"] != "FieldsV1" || fields["f:subjects"] == nil || annotation == nil {
			return false
		}
		owned = true
	}
	return owned
}

func grantHelm(ctx context.Context, k cluster, systemUID, nsUID string, before, want object, guard func() error) (string, error) {
	m := child(before, "metadata")
	uid, rv := field(m, "uid"), field(m, "resourceVersion")
	annotation := "/metadata/annotations/" + strings.ReplaceAll(exportAnnotation, "/", "~1")
	patch := []object{
		{"op": "test", "path": "/metadata/uid", "value": uid},
		{"op": "test", "path": "/metadata/resourceVersion", "value": rv},
		{"op": "test", "path": annotation, "value": "sha256:" + baseHash},
		{"op": "test", "path": "/roleRef", "value": before["roleRef"]},
		{"op": "test", "path": "/subjects", "value": before["subjects"]},
		{"op": "replace", "path": "/subjects", "value": want["subjects"]},
		{"op": "replace", "path": annotation, "value": "sha256:" + helmHash},
	}
	var version string
	for _, preview := range []bool{true, false} {
		if !preview {
			if err := guard(); err != nil {
				return "", err
			}
		}
		if err := checkUID(ctx, k, systemUID, nsUID); err != nil {
			return "", err
		}
		got, err := k.grant(ctx, id(want), patch, preview)
		if err != nil {
			return "", err
		}
		version = field(child(got, "metadata"), "resourceVersion")
		if field(child(got, "metadata"), "uid") != uid || !equivalent(want, got, "ClusterRoleBinding") ||
			!owns(got) || !ownsGrant(got) || !preview && version == rv {
			return "", errForeign
		}
	}
	return version, nil
}

// The approved position includes all object identities and the two binding
// versions. Read the entire set back between writes. Never retry a write on
// an ambiguous response, even if a subsequent run could resume it.
func enroll(ctx context.Context, k cluster, c instance.Config, opts Options, base, target []object, live map[string]object) (Result, error) {
	var out Result
	e, err := derive(c, base, target)
	if err != nil {
		return out, err
	}
	s, err := e.check(ctx, k, c, live)
	if err != nil {
		return out, err
	}
	for _, o := range e.steps[s.done:] {
		out.Proposed = append(out.Proposed, describeEnrollment(o))
	}
	out.Pending = s.pending
	out.Verified = s.done == len(e.steps) && s.pending == ""
	if opts.PlanOnly || out.Verified {
		return out, nil
	}
	if len(out.Proposed) > 0 && (opts.Authorize == nil || !opts.Authorize(c, slices.Clone(out.Proposed))) {
		return out, errors.New("explicit approval is required for Helm enrollment and its cluster-wide privileges")
	}
	systemUID := c.Cluster.Trust.SystemUID
	var written string
	for {
		live, pending, err := e.confirm(ctx, k, c, s)
		if err != nil {
			return out, err
		}
		if written != "" {
			out.Applied = append(out.Applied, written)
			written = ""
		}
		out.Pending = pending
		if pending != "" {
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(3 * time.Second):
				continue
			}
		}
		nsUID := s.uids["Namespace/"+namespace]
		if s.done == len(e.steps) {
			if err := checkUID(ctx, k, systemUID, nsUID); err != nil {
				return out, err
			}
			out.Verified = true
			return out, nil
		}
		o := e.steps[s.done]
		key := id(o)
		// A waiting HelmRelease or a substituted service account between
		// dry run and activation invalidates the operator's approval.
		guard := func() error {
			_, pending, err := e.confirm(ctx, k, c, s)
			if err == nil && pending != "" {
				return errChanged
			}
			return err
		}
		if key == helmCRB || key == adminCRB {
			s.versions[key], err = grantHelm(ctx, k, systemUID, nsUID, live[key], bind(o, nsUID), guard)
		} else {
			s.uids[key], err = submit(ctx, k, systemUID, nsUID, o, guard)
		}
		if err != nil {
			return out, fmt.Errorf("cannot confirm Helm enrollment of %s, inspect the live state before resuming, %w", key, err)
		}
		written = describeEnrollment(o)
		s.done++
	}
}
