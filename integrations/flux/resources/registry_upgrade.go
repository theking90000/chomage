package resources

import (
	"maps"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// BeforeDelegation reconstructs the exact prior bootstrap policy from the
// current renderer. Preserve distribution-specific rules and instance IDs.
// The delivery planner compares the whole object before replacing its spec.
func BeforeDelegation(o kubernetes.Object) (kubernetes.Object, bool) {
	o, _ = BeforePackageResolution(o)
	type fields = kubernetes.Fields
	if o.Kind != "ValidatingAdmissionPolicy" && o.Kind != "ValidatingAdmissionPolicyBinding" {
		return o, false
	}
	spec := maps.Clone(o.Fields["spec"].(fields))
	o.Fields = fields{"spec": spec}
	name := o.Metadata.Name
	if name == AccessController+"-roles" || name == PermissionRules {
		delete(spec, "paramKind")
		delete(spec, "paramRef")
		if o.Kind == "ValidatingAdmissionPolicyBinding" {
			return o, true
		}
	} else if o.Kind == "ValidatingAdmissionPolicyBinding" {
		return o, false
	}
	const external = `!r.apiGroups[0].matches(` + externalGroupPattern + `)`
	var current, previous string
	switch name {
	case Operator:
		v := spec["validations"].([]fields)
		spec["validations"] = v[:len(v)-1]
		return o, true
	case AccessController + "-roles":
		current, previous = publisherRoleGroups, external+" && "
	case PermissionRules:
		current, previous = publisherPermissionGroups, " "+external
	case DefinitionSourcePolicy:
		current, previous = publisherSourceName, definitionName
	case coreapi.DefinitionInstaller + "-kustomizations":
		current, previous = publisherSyncSource, `object.spec.serviceAccountName=='`+coreapi.DefinitionInstaller+`' &&
object.spec.sourceRef.kind=='OCIRepository' && object.spec.sourceRef.name==object.metadata.name &&
`
	default:
		return o, false
	}
	rule := maps.Clone(spec["validations"].([]fields)[0])
	rule["expression"] = strings.Replace(rule["expression"].(string), current, previous, 1)
	spec["validations"] = []fields{rule}
	return o, true
}

// BeforePackageResolution recognizes only the exact preceding policy.
func BeforePackageResolution(o kubernetes.Object) (kubernetes.Object, bool) {
	type fields = kubernetes.Fields
	if o.Kind != "ValidatingAdmissionPolicy" {
		return o, false
	}
	var replace *strings.Replacer
	switch o.Metadata.Name {
	case DefinitionSourcePolicy:
		replace = strings.NewReplacer(packageSourceNames, publisherSourceName, packageValidation(), sourceValidation())
	case AccessController + "-roles":
		replace = strings.NewReplacer(readRole, "")
	case AccessController + "-rolebindings":
		replace = strings.NewReplacer(runtimeBindingName, providerBindingName)
	default:
		return o, false
	}
	spec := maps.Clone(o.Fields["spec"].(fields))
	rule := maps.Clone(spec["validations"].([]fields)[0])
	rule["expression"] = replace.Replace(rule["expression"].(string))
	spec["validations"] = []fields{rule}
	o.Fields = fields{"spec": spec}
	return o, true
}
