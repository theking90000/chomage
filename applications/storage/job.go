package main

import (
	"slices"
	"strings"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func args(mode, relative string) []any {
	return []any{mode, strings.ReplaceAll(relative, "$", "$$")}
}

func matchesJob(job *object, t target, id, mode, relative string) bool {
	pod, _, _ := u.NestedMap(job.Object, "spec", "template", "spec")
	containers, _, _ := u.NestedSlice(pod, "containers")
	volumes, _, _ := u.NestedSlice(pod, "volumes")
	if len(containers) != 1 || len(volumes) != 1 {
		return false
	}
	container, _ := containers[0].(fields)
	volume, _ := volumes[0].(fields)
	got, _, _ := u.NestedSlice(container, "args")
	root, _, _ := u.NestedString(volume, "hostPath", "path")
	return job.GetLabels()[owner] == id && meta.IsControlledBy(job, t.pool) && pod["nodeName"] == t.machine && root == t.root && slices.Equal(got, args(mode, relative))
}

func (c reconciler) job(t target, id, mode, relative string) *object {
	labels := fields{owner: id}
	o := t.pool
	return &object{Object: fields{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": fields{"name": "pvc-" + id, "namespace": c.namespace, "labels": labels,
			"ownerReferences": []any{fields{"apiVersion": o.GetAPIVersion(), "kind": "StoragePool", "name": o.GetName(), "uid": string(o.GetUID()), "controller": true}}},
		"spec": fields{"backoffLimit": int64(1), "activeDeadlineSeconds": int64(180),
			"template": fields{"metadata": fields{"labels": labels}, "spec": fields{
				"nodeName": t.machine, "automountServiceAccountToken": false, "restartPolicy": "Never",
				"volumes": []any{fields{"name": "pool", "hostPath": fields{"path": t.root, "type": "Directory"}}},
				"containers": []any{fields{
					"name": "prepare", "image": c.image, "args": args(mode, relative),
					"volumeMounts": []any{fields{"name": "pool", "mountPath": "/pool", "readOnly": mode == "verify"}},
					"securityContext": fields{"runAsUser": int64(0), "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true,
						"capabilities": fields{"drop": []any{"ALL"}}, "seccompProfile": fields{"type": "RuntimeDefault"}},
				}},
			}}},
	}}
}
