package resources

import (
	"encoding/json"

	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Application definitions are owned by bootstrap. The platform installer
// remains restricted to the APIs in its pinned bundle.
func applicationDefinitions(c intent.Config) ([]kubernetes.Object, map[string][]string) {
	var objects []kubernetes.Object
	groups := map[string][]string{}
	for _, d := range c.Catalog().ApplicationDefinitions() {
		s := d.Spec
		v1.SetDefaults_CustomResourceDefinitionSpec(&s)
		o := kubernetes.Resource("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", d.Name, kubernetes.Fields{"spec": fluxSpec(s)})
		o.Metadata.Labels = map[string]string{intent.ApplicationLabel: d.Application}
		objects = append(objects, o)
		groups[s.Group] = append(groups[s.Group], s.Names.Plural)
	}
	return objects, groups
}

const APIApproval = "chomage.dev/application-apis"

// Retain the approved group/plural pairs on each affected grant. An interrupted
// update can then verify the exact previous renderer independently for each.
func approval(o kubernetes.Object, groups map[string][]string) kubernetes.Object {
	if len(groups) > 0 {
		data, _ := json.Marshal(groups)
		o.Metadata.Annotations = map[string]string{APIApproval: string(data)}
	}
	return o
}

// PreviousApproval reconstructs only previously authorized external rules.
// Its result is for comparison with managed objects, never for applying.
func PreviousApproval(c intent.Config, kind, value string) (kubernetes.Object, bool) {
	var groups map[string][]string
	if value != "" && json.Unmarshal([]byte(value), &groups) != nil {
		return kubernetes.Object{}, false
	}
	for g, names := range groups {
		if !catalog.ExternalGroup(g) || len(names) == 0 || len(intent.GroupResources(g)) != 0 {
			return kubernetes.Object{}, false
		}
		for _, name := range names {
			if len(validation.IsDNS1035Label(name)) != 0 {
				return kubernetes.Object{}, false
			}
		}
	}
	var o kubernetes.Object
	switch kind {
	case "Role":
		o = instanceRole(c, groups)
	case "ValidatingAdmissionPolicy":
		o = permissionAdmission(groups)[0]
	default:
		return kubernetes.Object{}, false
	}
	return Owned(c, []kubernetes.Object{o})[0], true
}
