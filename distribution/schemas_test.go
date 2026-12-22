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
		{"core editor networking updater", "operator access network permission editor updater"},
		{"core editor networking", "operator access network permission editor"},
		{"core networking", "operator access network"},
	} {
		got, err := selectImages(strings.Fields(tc.selected))
		if err != nil || !slices.Equal(got, strings.Fields(tc.want)) {
			t.Errorf("%s selected %v, %v", tc.selected, got, err)
		}
	}
	for _, invalid := range []string{
		"core networking updater", "networking", "core", "core core networking", "core networking unknown",
	} {
		if _, err := selectImages(strings.Fields(invalid)); err == nil {
			t.Errorf("accepted invalid distribution %q", invalid)
		}
	}
}
