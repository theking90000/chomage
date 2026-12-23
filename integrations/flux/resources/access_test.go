package resources

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestDelegatedAdmission(t *testing.T) {
	type fields = kubernetes.Fields
	c := config(t)
	instance := c.Cluster.Trust.SystemUID
	const uid = "11223344-5566-7788-9900-aabbccddeeff"
	const group = "http.chomage.dev"
	registry := coreapi.Registry{RuntimeRules: []coreapi.RuntimeRule{{APIGroups: []string{coreapi.Group}, Resources: []string{"machines"}, Verbs: []string{"get"}, ResourceNames: []string{"one"}}}, Repository: "example.org/charts", APIGroups: map[string]string{group: "http"}}
	approval := registry.Approval("test")
	id := approval[coreapi.GroupApprovalPrefix+group]
	username := "system:serviceaccount:chomage-apps:" + id
	var old fields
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
		input := fields{"object": o, "oldObject": nil, "variables": vars, "request": fields{"operation": operation, "namespace": m["namespace"], "userInfo": fields{"username": username}}, "params": fields{"data": approval}}
		if old != nil {
			input["oldObject"] = old
		}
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
		labels := fields{OwnerLabel: coreapi.WorkloadOwner, InstanceLabel: instance}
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
		rule["apiGroups"] = []string{coreapi.Group}
		check(AccessController+"-roles", role, "CREATE", false)
		rule["apiGroups"] = []string{group}
		check(AccessController+"-roles", role, "CREATE", sync)
		if !sync {
			labels[coreapi.PublisherLabel] = id
		}
		check(AccessController+"-roles", role, "CREATE", true)
		delete(approval, coreapi.GroupApprovalPrefix+group)
		check(AccessController+"-roles", role, "CREATE", false)
		check(AccessController+"-roles", role, "DELETE", true)
		approval[coreapi.GroupApprovalPrefix+group] = id
		rule["apiGroups"] = []string{"http.example.org"}
		rule["resources"] = []string{"*"}
		check(AccessController+"-roles", role, "CREATE", false)
		binding := fields{"metadata": meta, "roleRef": fields{"apiGroup": accessRBAC, "kind": "Role", "name": name}, "subjects": []fields{subject}}
		check(AccessController+"-rolebindings", binding, "CREATE", true)
		subject["namespace"] = "kube-system"
		check(AccessController+"-rolebindings", binding, "CREATE", false)
	}
	labels := fields{coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: uid, InstanceLabel: instance, coreapi.RegistryLabel: "test"}
	meta := fields{"labels": labels, "namespace": coreapi.DefaultWorkloads, "name": definitions.Name("web"), "ownerReferences": []fields{{"controller": true, "kind": "Application", "apiVersion": distribution.APIVersion("Application"), "uid": uid, "name": "web"}}}
	src := definitions.Source("example.org/charts/http", "sha256:"+strings.Repeat("a", 64), "test", "")
	ks := definitions.Sync("web", uid, instance, "")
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
	meta["name"] = definitions.PackageName("web")
	pkg := definitions.PackageSource(coreapi.Application{Package: coreapi.Package{Registry: "test", Name: "http"}, Version: "1.0.0"}, registry, "example.org/charts/http")
	check(DefinitionSourcePolicy, fields{"metadata": meta, "spec": pkg}, "CREATE", true)
	pkg["url"] = "oci://example.org/other/http"
	check(DefinitionSourcePolicy, fields{"metadata": meta, "spec": pkg}, "CREATE", false)
	{
		name := ReadPrefix + "web"
		labels := fields{OwnerLabel: coreapi.WorkloadOwner, InstanceLabel: instance, RuntimeLabel: "true", coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: uid, coreapi.RegistryLabel: "test"}
		m := fields{"name": name, "namespace": coreapi.DefaultWorkloads, "labels": labels}
		rule := fields{"apiGroups": []string{coreapi.Group}, "resources": []string{"machines"}, "verbs": []string{"get"}, "resourceNames": []string{"one"}}
		role := fields{"metadata": m, "rules": []fields{rule}}
		check(AccessController+"-roles", role, "CREATE", true)
		binding := fields{"metadata": m, "roleRef": fields{"apiGroup": accessRBAC, "kind": "Role", "name": name}, "subjects": []fields{{"kind": "ServiceAccount", "name": coreapi.ApplicationAccount(uid), "namespace": coreapi.ApplicationNamespace("web")}}}
		check(AccessController+"-rolebindings", binding, "CREATE", true)
		rule["resourceNames"] = []string{"one", "two"}
		check(AccessController+"-roles", role, "CREATE", false)
		delete(rule, "resourceNames")
		check(AccessController+"-roles", role, "CREATE", false)
		delete(approval, "test.reads")
		check(AccessController+"-roles", role, "DELETE", true)
	}
	// Publisher access follows the authenticated account and its exact
	// admitted source, independent of labels a chart may include.
	meta["name"] = id
	src = definitions.Source("example.org/charts/http", "sha256:"+strings.Repeat("a", 64), "test", "")
	source := fields{"metadata": meta, "spec": src}
	check(DefinitionSourcePolicy, source, "CREATE", true)
	src["url"] = "oci://example.org/charts/sibling"
	check(DefinitionSourcePolicy, source, "CREATE", false)
	meta["name"] = definitions.Name("web")
	ks = definitions.Sync("web", uid, instance, id)
	sync := fields{"metadata": meta, "spec": ks}
	check(coreapi.DefinitionInstaller+"-kustomizations", sync, "CREATE", true)
	ks["sourceRef"].(fields)["name"] = meta["name"]
	check(coreapi.DefinitionInstaller+"-kustomizations", sync, "CREATE", false)
	definition := func(appUID string) fields {
		return fields{
			"metadata": fields{"labels": fields{OwnerLabel: definitions.Owner, InstanceLabel: instance, coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: appUID, coreapi.PublisherLabel: id, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultWorkloads, "kustomize.toolkit.fluxcd.io/name": definitions.Name("web")}},
			"spec":     fields{"group": group, "scope": "Namespaced", "names": fields{"plural": "httpmessages"}, "versions": []fields{{"name": "v1", "served": true, "storage": true}}},
		}
	}
	crd := definition(uid)
	check(PublisherPolicy, crd, "CREATE", true)
	match := admissionProgram(t, policies[PublisherPolicy]["matchConditions"].([]fields)[0]["expression"].(string))
	probe := func(user string, dryRun bool, metadata fields, want bool) {
		t.Helper()
		result, _, err := match.Eval(fields{
			"request": fields{"userInfo": fields{"username": user}, "dryRun": dryRun},
			"object":  fields{"metadata": metadata},
		})
		if err != nil || result.Value() != want {
			t.Fatalf("publisher admission match = %v, want %t: %v", result, want, err)
		}
	}
	probe(username, false, fields{}, true)
	probe("bootstrap", true, crd["metadata"].(fields), true)
	probe("bootstrap", true, fields{}, false)
	probe("bootstrap", false, crd["metadata"].(fields), false)
	check(coreapi.DefinitionInstaller, crd, "CREATE", false)
	old = definition(uid)
	check(PublisherPolicy, crd, "UPDATE", true)
	old = definition(instance)
	check(PublisherPolicy, crd, "UPDATE", false)
	old = nil
	for _, invalid := range []string{"git.chomage.dev", "nested.http.chomage.dev", "networking.chomage.dev", "http.chomage.dev.example.org"} {
		approval[coreapi.GroupApprovalPrefix+invalid] = id
		crd["spec"].(fields)["group"] = invalid
		check(PublisherPolicy, crd, "CREATE", false)
	}
	crd["spec"].(fields)["group"] = group
	username += "other"
	check(PublisherPolicy, crd, "CREATE", false)
	username = "system:serviceaccount:chomage-apps:" + id
	delete(approval, coreapi.GroupApprovalPrefix+group)
	check(PublisherPolicy, crd, "CREATE", false)
}

func TestPublisherRelease(t *testing.T) {
	type fields = kubernetes.Fields
	pkg := coreapi.Package{Registry: "test", Name: "charts/http"}
	reg := coreapi.Registry{Repository: "example.org", APIGroups: map[string]string{"http.chomage.dev": pkg.Name}}
	chart := func(path string) fields {
		return definitions.ChartSource(coreapi.Application{Package: pkg, Version: "1.0.0"}, reg, path)
	}
	release := func(chart fields) fields {
		return fields{"spec": fields{"chart": chart}, "metadata": fields{"ownerReferences": []fields{{"uid": "web"}}}}
	}
	previous := release(chart("example.org/charts/http"))
	program := admissionProgram(t, publisherRelease)
	check := func(next fields, want bool) {
		t.Helper()
		result, _, err := program.Eval(fields{"object": release(next), "oldObject": previous,
			"variables": fields{"registry": pkg.Registry, "source": next["spec"]},
			"params":    fields{"data": reg.Approval(pkg.Registry)}})
		if want && (err != nil || result.Value() != true) || !want && err == nil && result.Value() == true {
			t.Fatalf("release allowed=%t got %v (%v)", want, result, err)
		}
	}
	next := chart("example.org/charts/http")
	next["spec"].(fields)["ref"] = fields{"tag": "1.0.1"}
	check(next, true)
	check(chart("example.org/charts/other"), false)
	delete(next["metadata"].(fields)["labels"].(fields), coreapi.PublisherLabel)
	check(next, false)
}
