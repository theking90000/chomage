package main

import (
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

func TestPlatformGitBlockers(t *testing.T) {
	for _, tc := range []struct {
		reason, status string
	}{
		{"GitSyncSuspended", "False"},
		{"GitSyncStalled", "False"},
		{"GitSyncFailed", "False"},
		{"WaitingForGit", "Unknown"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			app := controller.Resource("Application")
			app.SetNamespace("apps")
			app.SetName(coreapi.PlatformName)
			app.SetGeneration(2)
			source := controller.Resource("OCIRepository")
			source.Object["spec"] = fields{}
			cluster, sync := platformInputs(app, source)
			switch tc.reason {
			case "GitSyncSuspended":
				sync.Object["spec"].(fields)["suspend"] = true
			case "GitSyncFailed":
				sync.Object["status"].(fields)["conditions"].([]any)[0].(fields)["status"] = "False"
			default:
				sync.Object["status"].(fields)["conditions"] = []any{fields{"type": "Stalled", "status": "True", "observedGeneration": int64(2)}}
				if tc.reason == "WaitingForGit" {
					sync.SetGeneration(3) // A previous stall cannot block a newer attempt.
				}
			}
			api := fake.NewClientBuilder().WithStatusSubresource(app).WithObjects(app, sync).Build()
			c := applicationController{Client: api, live: api}
			ok, err := c.stableDeclarations(t.Context(), app, cluster, packageRegistry(app), source.GetLabels()["chomage.dev/instance"])
			if ok || err != nil {
				t.Fatalf("unexpected delegation result %v %v", ok, err)
			}
			if err := api.Get(t.Context(), client.ObjectKeyFromObject(app), app); err != nil {
				t.Fatal(err)
			}
			cond := app.Object["status"].(fields)["conditions"].([]any)[0].(fields)
			if cond["reason"] != tc.reason || cond["status"] != tc.status || cond["observedGeneration"] != app.GetGeneration() ||
				!strings.Contains(cond["message"].(string), "Kustomization/chomage") {
				t.Fatalf("unexpected Git sync condition %v", cond)
			}
		})
	}
}
