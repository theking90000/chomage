package intent

import (
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
)

func TestSelectNetwork(t *testing.T) {
	for _, spec := range []string{"{talos: v1.14.8}", "\n  talos: v1.14.8"} {
		f := Files{"x.yaml": []byte("apiVersion: chomage.dev/v1\nkind: Cluster\nmetadata: {name: workshop}\nspec: " + spec + " # kept\n")}
		if err := f.SelectNetwork("backbone"); err != nil {
			t.Fatal(err)
		}
		rr, err := f.resources()
		var cl coreapi.ClusterSpec
		if err != nil || content(rr[0], &cl) != nil || cl.Network != "backbone" || cl.Talos != "v1.14.8" {
			t.Fatal("failed to preserve Cluster", err)
		}
	}
}
