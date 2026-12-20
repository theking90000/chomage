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
func clientFields(o kubernetes.Object) []string {
	if strings.HasPrefix(o.Metadata.Namespace, intent.ClientPrefix) {
		switch o.Kind {
		case "Role":
			if o.Metadata.Name == flux.ClientAccount {
				return []string{"rules"}
			}
		case "ServiceAccount":
			if o.Metadata.Name == flux.ClientAccount {
				return []string{"imagePullSecrets"}
			}
		case "HelmRelease":
			return []string{"values"}
		case "OCIRepository":
			return []string{"url", "ref", "secretRef"}
		}
	}
	return nil
}

func clientChange(o kubernetes.Object, live, got, want kubernetes.Fields) (*action, error) {
	a := conditional(o, live)
	old, desired, prefix := got, want, ""
	if o.Kind == "HelmRelease" || o.Kind == "OCIRepository" {
		old, desired, prefix = child(got, "spec"), child(want, "spec"), "/spec"
	}
	for _, name := range clientFields(o) {
		if reflect.DeepEqual(old[name], desired[name]) {
			continue
		}
		if _, exists := old[name]; exists && (prefix == "" && !owned(live, name) || prefix != "" && !owned(live, "spec", name)) {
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
