package grafana

import (
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestHomeDashboard(t *testing.T) {
	renderChart(t, discoveryValues+",theme=typo", "theme")
	renderChart(t, discoveryValues+",home.title=", "title")
	renderChart(t, discoveryValues, "enabled", "--set-string", "home.enabled=false")
	for _, tc := range []struct{ settings, title, theme string }{
		{"", "Chomage", "dark"},
		{",theme=light,home.title=Team \"East\"", "Team \"East\"", "light"},
		{",theme=system,home.enabled=false", "", "system"},
	} {
		s := renderChart(t, discoveryValues+tc.settings, "", "--set-json", "discoveryNamespaces=[]")
		if !strings.Contains(s, `GF_USERS_DEFAULT_THEME, value: "`+tc.theme+`"`) {
			t.Fatal(tc.theme)
		}
		for _, key := range []string{"grafana-home", "GF_DASHBOARDS_DEFAULT_HOME_DASHBOARD_PATH", "/etc/grafana/home/home.json"} {
			if strings.Contains(s, key) != (tc.title != "") {
				t.Fatalf("unexpected %s with %q", key, tc.settings)
			}
		}
		if tc.title == "" {
			continue
		}
		var cm corev1.ConfigMap
		for _, doc := range strings.Split(s, "\n---\n") {
			if strings.Contains(doc, "kind: ConfigMap") && strings.Contains(doc, "name: grafana-home") {
				if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
					t.Fatal(err)
				}
			}
		}
		var home struct {
			Title  string
			Panels []struct {
				Type    string
				Options struct {
					ShowSearch, ShowStarred, ShowRecentlyViewed bool
					Tags                                        []string
				}
			}
		}
		if err := json.Unmarshal([]byte(cm.Data["home.json"]), &home); err != nil {
			t.Fatal(err)
		}
		var apps, starred, recent bool
		for _, p := range home.Panels {
			if p.Type != "dashlist" {
				continue
			}
			o := p.Options
			apps = apps || (o.ShowSearch && len(o.Tags) == 1 && o.Tags[0] == "chomage")
			starred = starred || o.ShowStarred
			recent = recent || o.ShowRecentlyViewed
		}
		if home.Title != tc.title || !apps || !starred || !recent {
			t.Fatalf("incomplete home for %q", tc.settings)
		}
	}
}
