package instance

import (
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
)

func TestSelectNetwork(t *testing.T) {
	for _, spec := range []string{"{talos: v1.14.8}", "\n  talos: v1.14.8"} {
		f := resources.Files{"x.yaml": []byte("apiVersion: chomage.dev/v1\nkind: Cluster\nmetadata: {name: workshop}\nspec: " + spec + " # kept\n")}
		if err := SelectNetwork(f, "backbone"); err != nil {
			t.Fatal(err)
		}
		rr, err := reader.Parse(f)
		var cl coreapi.ClusterSpec
		if err != nil || rr[0].Decode(&cl) != nil || cl.Network != "backbone" || cl.Talos != "v1.14.8" {
			t.Fatal("failed to preserve Cluster", err)
		}
	}
}
