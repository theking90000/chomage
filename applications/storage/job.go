package main

import (
	"strings"

	"github.com/theking90000/chomage/applications/storage/config"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const mountRevision = "storage.chomage.dev/mount-transition"

func jobName(o *object) string { return "storage-" + string(o.GetUID()) }
func ownedJob(j, o *object) bool {
	return meta.IsControlledBy(j, o) && j.GetLabels()[owner] == string(o.GetUID())
}

func (c reconciler) job(o *object, a config.Allocation, root, machine, fs, rev string) *object {
	labels := fields{owner: string(o.GetUID())}
	return &object{Object: fields{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": fields{"name": jobName(o), "namespace": c.namespace, "labels": labels, "annotations": fields{mountRevision: rev},
			"ownerReferences": []any{fields{"apiVersion": o.GetAPIVersion(), "kind": "LocalStorage", "name": o.GetName(), "uid": string(o.GetUID()), "controller": true}}},
		"spec": fields{"backoffLimit": int64(1), "activeDeadlineSeconds": int64(180),
			"template": fields{"metadata": fields{"labels": labels}, "spec": fields{
				"nodeName": machine, "automountServiceAccountToken": false, "restartPolicy": "Never",
				"volumes": []any{fields{"name": "pool", "hostPath": fields{"path": root, "type": "Directory"}}},
				"containers": []any{fields{
					"name": "prepare", "image": c.image, "args": []any{"worker", strings.ReplaceAll(a.Path, "$", "$$"), fs},
					"volumeMounts": []any{fields{"name": "pool", "mountPath": "/pool"}},
					"securityContext": fields{"runAsUser": int64(0), "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true,
						"capabilities": fields{"drop": []any{"ALL"}}, "seccompProfile": fields{"type": "RuntimeDefault"}},
				}},
			}}},
	}}
}
