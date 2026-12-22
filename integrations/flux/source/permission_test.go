package source

import (
	"slices"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
)

func TestPermissionGrantScopesGitAccess(t *testing.T) {
	p := editorapi.Permission{Application: "console", Rules: []editorapi.PermissionRule{
		{APIGroups: []string{networkingapi.Group}, Resources: []string{"*"}, Verbs: []string{"list"}},
		{APIGroups: []string{coreapi.Group}, Resources: []string{"keys/ciphertext"}, Verbs: []string{"get"}, ResourceNames: []string{"peer"}},
	}}
	role, _ := PermissionGrant(coreapi.DefaultSync, "read", p, "11223344-5566-7788-9900-aabbccddeeff")
	for _, rule := range role.Rules {
		if !slices.Equal(rule.APIGroups, []string{"git.chomage.dev"}) {
			t.Fatal("editor permission granted live access")
		}
	}
	network := role.Rules[0].Resources
	slices.Sort(network)
	if !slices.Equal(network, []string{"clusteraccesses.networking.chomage.dev", "networkmembers.networking.chomage.dev", "networks.networking.chomage.dev"}) {
		t.Fatal("wildcard must cover only base resources in its group", network)
	}
	if key := role.Rules[1]; !slices.Equal(key.Resources, []string{"keys.chomage.dev/ciphertext"}) || !slices.Equal(key.ResourceNames, []string{"peer"}) {
		t.Fatal("ciphertext access lost its scope")
	}
}
