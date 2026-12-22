package resources

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestDelegatedAdmission(t *testing.T) {
	type fields = kubernetes.Fields
	c := config(t)
	instance := c.Cluster.Trust.SystemUID
	const uid = "11223344-5566-7788-9900-aabbccddeeff"
	policies := map[string]fields{}
	for _, o := range accessResources(c) {
		if o.Kind == "ValidatingAdmissionPolicy" {
			policies[o.Metadata.Name] = o.Fields["spec"].(fields)
		}
	}
	check := func(id string, o fields, operation string, allowed bool) {
		t.Helper()
		spec := policies[id]
		if spec == nil {
			t.Fatalf("missing policy %s", id)
		}
		m := o["metadata"].(fields)
		vars := fields{}
		input := fields{"object": o, "oldObject": nil, "variables": vars, "request": fields{"operation": operation, "namespace": m["namespace"]}, "params": fields{"data": fields{"test": "example.org/charts", "test.credential": ""}}}
		if operation == "DELETE" {
			input["oldObject"], input["object"] = o, nil
		}
		for _, v := range spec["variables"].([]fields) {
			result, _, err := admissionProgram(t, v["expression"].(string)).Eval(input)
			if err != nil {
				t.Fatal(err)
			}
			vars[v["name"].(string)] = result
		}
		result, _, err := admissionProgram(t, spec["validations"].([]fields)[0]["expression"].(string)).Eval(input)
		if allowed && (err != nil || result.Value() != true) || !allowed && err == nil && result.Value() == true {
			t.Fatalf("%s %s allowed=%t, got %v (%v)", id, operation, allowed, result, err)
		}
	}
	for _, target := range []string{"chomage-app-web", "chomage-work-default"} {
		id := uid
		if strings.HasPrefix(target, coreapi.WorkloadPrefix) {
			id = ""
		}
		for _, obj := range WorkloadAccess(instance, target, id) {
			raw, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			var o fields
			if err = json.Unmarshal(raw, &o); err != nil {
				t.Fatal(err)
			}
			policy := AccessController + "-" + strings.ToLower(obj.Kind) + "s"
			check(policy, o, "CREATE", true)
			if obj.Kind != "Namespace" {
				check(policy, o, "DELETE", true)
			}
			switch obj.Kind {
			case "Namespace":
				o["metadata"].(fields)["name"] = "foreign"
			case "ServiceAccount":
				o["automountServiceAccountToken"] = true
			case "RoleBinding":
				o["roleRef"].(fields)["name"] = "cluster-admin"
			}
			check(policy, o, "CREATE", false)
		}
	}
	for _, sync := range []bool{false, true} {
		labels := fields{OwnerLabel: intent.WorkloadOwner, InstanceLabel: instance}
		name := ExtensionReconciler
		subject := fields{"name": name, "namespace": coreapi.DefaultSync, "kind": "ServiceAccount"}
		verbs := []string{"get", "list", "watch", "create", "patch", "update", "delete"}
		if !sync {
			name = "chomage-api-web"
			labels[coreapi.ApplicationLabel], labels[coreapi.ApplicationUIDLabel] = "web", uid
			subject["name"], subject["namespace"] = coreapi.ApplicationAccount(uid), coreapi.ApplicationNamespace("web")
			verbs = []string{"get", "list", "watch"}
		}
		meta := fields{"name": name, "namespace": coreapi.DefaultWorkloads, "labels": labels}
		rule := fields{"apiGroups": []string{"http.example.org"}, "resources": []string{"httpmessages"}, "verbs": verbs}
		role := fields{"metadata": meta, "rules": []fields{rule}}
		check(AccessController+"-roles", role, "CREATE", true)
		check(AccessController+"-roles", role, "DELETE", true)
		rule["apiGroups"] = []string{intent.CoreGroup}
		check(AccessController+"-roles", role, "CREATE", false)
		rule["apiGroups"] = []string{"http.example.org"}
		rule["resources"] = []string{"*"}
		check(AccessController+"-roles", role, "CREATE", false)
		binding := fields{"metadata": meta, "roleRef": fields{"apiGroup": accessRBAC, "kind": "Role", "name": name}, "subjects": []fields{subject}}
		check(AccessController+"-rolebindings", binding, "CREATE", true)
		subject["namespace"] = "kube-system"
		check(AccessController+"-rolebindings", binding, "CREATE", false)
	}
	labels := fields{coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: uid, InstanceLabel: instance, coreapi.RegistryLabel: "test"}
	meta := fields{"labels": labels, "namespace": coreapi.DefaultWorkloads, "name": definitions.Name("web"), "ownerReferences": []fields{{"controller": true, "kind": "Application", "apiVersion": intent.APIVersion("Application"), "uid": uid, "name": "web"}}}
	src := definitions.Source("example.org/charts/http", "sha256:"+strings.Repeat("a", 64), "test", "")
	ks := definitions.Sync("web", uid, instance)
	for resource, spec := range map[string]fields{"ocirepositories": src, "kustomizations": ks} {
		policy := coreapi.DefinitionInstaller + "-" + resource
		o := fields{"metadata": meta, "spec": spec}
		check(policy, o, "CREATE", true)
		if resource == "ocirepositories" {
			spec["url"] = "oci://example.org/other/http"
		} else {
			spec["serviceAccountName"] = "default"
		}
		check(policy, o, "CREATE", false)
	}
}
