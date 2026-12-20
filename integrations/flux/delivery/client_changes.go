package delivery

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// These are the only fields controlled by the Application and Permission
// declarations. Installer identities, post-renderers and subjects stay fixed.
func clientField(o kubernetes.Object, name string) bool {
	if !strings.HasPrefix(o.Metadata.Namespace, intent.ClientPrefix) {
		return false
	}
	switch o.Kind {
	case "Role":
		return o.Metadata.Name == flux.ClientAccount && name == "rules"
	case "ServiceAccount":
		return o.Metadata.Name == flux.ClientAccount && name == "imagePullSecrets"
	case "HelmRelease":
		return name == "values"
	case "OCIRepository":
		return name == "url" || name == "ref" || name == "secretRef"
	}
	return false
}

func clientChange(o kubernetes.Object, live, got, want kubernetes.Fields) (*action, error) {
	a := conditional(o, live)
	old, desired, prefix := got, want, ""
	if o.Kind == "HelmRelease" || o.Kind == "OCIRepository" {
		old, desired, prefix = child(got, "spec"), child(want, "spec"), "/spec"
	}
	for _, name := range []string{"rules", "imagePullSecrets", "values", "url", "ref", "secretRef"} {
		if !clientField(o, name) || reflect.DeepEqual(old[name], desired[name]) {
			continue
		}
		if _, exists := old[name]; exists && !owned(live, strings.Split(strings.TrimPrefix(prefix+"/"+name, "/"), "/")...) {
			return nil, errRole
		}
		op := kubernetes.Fields{"path": prefix + "/" + name}
		if value, ok := desired[name]; ok {
			op["op"], op["value"] = "add", value
			old[name] = value
		} else {
			op["op"] = "remove"
			delete(old, name)
		}
		a.patch = append(a.patch, op)
	}
	if len(a.patch) == 2 || !reflect.DeepEqual(got, want) {
		return nil, fmt.Errorf("protected %s %s drifted, inspect before repair", o.Kind, o.Metadata.Name)
	}
	return a, nil
}
