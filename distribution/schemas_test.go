package distribution

import (
	"slices"
	"strings"
	"testing"
)

func TestComponentSelection(t *testing.T) {
	for _, tc := range []struct {
		selected string
		want     string
	}{
		{"core editor networking updater", "core/operator core/access networking/network editor/permission editor/editor updater/updater"},
		{"core editor networking", "core/operator core/access networking/network editor/permission editor/editor"},
		{"core networking updater", "core/operator core/access networking/network updater/updater"},
		{"core networking", "core/operator core/access networking/network"},
	} {
		selected, err := selectComponents(strings.Fields(tc.selected))
		var got []string
		for _, c := range selected {
			got = append(got, c.Application+"/"+c.Image)
		}
		if err != nil || !slices.Equal(got, strings.Fields(tc.want)) {
			t.Errorf("%s selected %v, %v", tc.selected, got, err)
		}
	}
	for _, invalid := range []string{
		"networking", "core", "core core networking", "core networking unknown",
	} {
		if _, err := selectComponents(strings.Fields(invalid)); err == nil {
			t.Errorf("accepted invalid distribution %q", invalid)
		}
	}
}
