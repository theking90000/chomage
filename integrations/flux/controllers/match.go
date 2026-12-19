package controllers

import (
	"maps"
	"net/netip"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
)

func bind(o object, nsUID string) object {
	if o["kind"] == "Namespace" {
		return o
	}
	copy := maps.Clone(o)
	meta := maps.Clone(child(o, "metadata"))
	annotations := maps.Clone(child(meta, "annotations"))
	annotations[namespaceAnnotation] = nsUID
	meta["annotations"], copy["metadata"] = annotations, meta
	return copy
}

func owns(o object) bool {
	m := child(o, "metadata")
	if !intent.UUID(field(m, "uid")) || field(m, "resourceVersion") == "" || m["deletionTimestamp"] != nil {
		return false
	}
	for _, entry := range array(m, "managedFields") {
		e, _ := entry.(object)
		if e["manager"] != manager || e["operation"] != "Update" || e["apiVersion"] != o["apiVersion"] || e["fieldsType"] != "FieldsV1" {
			continue
		}
		meta := child(e, "fieldsV1", "f:metadata")
		labels, annotations := child(meta, "f:labels"), child(meta, "f:annotations")
		if labels["f:"+flux.OwnerLabel] != nil && labels["f:"+flux.InstanceLabel] != nil &&
			annotations["f:"+exportAnnotation] != nil && (o["kind"] == "Namespace" || annotations["f:"+namespaceAnnotation] != nil) {
			return true
		}
	}
	return false
}

// MatchesSpec accepts only the API defaults used by the bootstrap installer.
func MatchesSpec(kind string, want, live map[string]any) bool {
	return equivalent(want, live, kind+"/spec")
}

// Compare all declared fields, including complete RBAC lists and pod
// templates. Only admit specific API defaults and server metadata. A
// matching label alone never establishes that an object is ours.
func equivalent(want, got any, path string) bool {
	return mismatch(want, got, path) == ""
}

// Report the field alone, never the contents of the admission response.
func mismatch(want, got any, path string) string {
	switch w := want.(type) {
	case object:
		g, ok := got.(object)
		if !ok {
			return path
		}
		for key, v := range w {
			if diff := mismatch(v, g[key], path+"/"+key); diff != "" {
				return diff
			}
		}
		for key, v := range g {
			if _, found := w[key]; !found && !admitted(path, key, v, g) {
				return path + "/" + key
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(w) != len(g) {
			return path
		}
		for i := range w {
			if diff := mismatch(w[i], g[i], path+"/*"); diff != "" {
				return diff
			}
		}
	default:
		// Kubernetes serializes resource.Quantity using its largest exact
		// suffix. Keep these exceptions local to the pinned export fields.
		if path == "ResourceQuota/spec/hard/pods" && w == "1000" && got == "1k" {
			return ""
		}
		if path == containerPath+"/resources/limits/cpu" && w == "1000m" && got == "1" {
			return ""
		}
		if !reflect.DeepEqual(want, got) {
			return path
		}
	}
	return ""
}

const podPath = "Deployment/spec/template/spec"
const containerPath = podPath + "/containers/*"

func admitted(path, key string, value any, parent object) bool {
	if !strings.Contains(path, "/") && key == "status" {
		return true
	}
	if _, rest, ok := strings.Cut(path, "/"); ok && rest == "metadata" {
		switch key {
		case "resourceVersion", "uid", "managedFields", "creationTimestamp", "generation":
			return true
		}
	}
	switch path {
	case "Namespace":
		return key == "spec" && reflect.DeepEqual(value, object{"finalizers": []any{"kubernetes"}})
	case "Namespace/metadata/labels":
		return key == "kubernetes.io/metadata.name" && value == namespace
	case "CustomResourceDefinition/spec":
		return key == "conversion" && reflect.DeepEqual(value, object{"strategy": "None"}) || key == "preserveUnknownFields" && value == false
	case "Service/spec":
		switch key {
		case "clusterIP":
			ip, err := netip.ParseAddr(field(parent, key))
			return err == nil && ip.IsGlobalUnicast()
		case "clusterIPs":
			return reflect.DeepEqual(value, []any{parent["clusterIP"]})
		case "ipFamilies":
			return reflect.DeepEqual(value, []any{"IPv4"}) || reflect.DeepEqual(value, []any{"IPv6"})
		case "ipFamilyPolicy":
			return value == "SingleStack"
		case "sessionAffinity":
			return value == "None"
		case "internalTrafficPolicy":
			return value == "Cluster"
		}
	case "Deployment/metadata/annotations":
		return key == "deployment.kubernetes.io/revision" && value == "1"
	case "Deployment/spec":
		switch key {
		case "revisionHistoryLimit":
			return value == float64(10)
		case "progressDeadlineSeconds":
			return value == float64(600)
		case "strategy":
			return reflect.DeepEqual(value, object{"type": "RollingUpdate", "rollingUpdate": object{"maxUnavailable": "25%", "maxSurge": "25%"}})
		}
	case "Deployment/spec/template/metadata":
		return key == "creationTimestamp" && value == nil
	case podPath:
		return key == "serviceAccount" && reflect.DeepEqual(value, parent["serviceAccountName"]) ||
			key == "restartPolicy" && value == "Always" || key == "dnsPolicy" && value == "ClusterFirst" ||
			key == "schedulerName" && value == "default-scheduler"
	case containerPath:
		return key == "terminationMessagePath" && value == "/dev/termination-log" ||
			key == "terminationMessagePolicy" && value == "File"
	case containerPath + "/env/*/valueFrom/fieldRef":
		return key == "apiVersion" && value == "v1"
	case containerPath + "/env/*/valueFrom/resourceFieldRef":
		// Kubernetes 1.37 serializes the omitted divisor as "0" in a
		// Deployment template. Explicit divisors still require an exact match.
		return key == "divisor" && (value == "0" || value == "1")
	case containerPath + "/livenessProbe/httpGet", containerPath + "/readinessProbe/httpGet":
		return key == "scheme" && value == "HTTP"
	case containerPath + "/livenessProbe", containerPath + "/readinessProbe":
		return key == "periodSeconds" && value == float64(10) || key == "failureThreshold" && value == float64(3) ||
			(key == "timeoutSeconds" || key == "successThreshold") && value == float64(1)
	}
	return false
}
