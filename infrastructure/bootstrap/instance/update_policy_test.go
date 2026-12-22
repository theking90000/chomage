package instance

import (
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/distribution"
)

func TestUpdatePolicy(t *testing.T) {
	c, _ := splitFixture(t)
	app := c.Applications["welcome"]
	app.Digest = "sha256:" + strings.Repeat("a", 64)
	c.Applications["welcome"] = app
	c.Applications["second"] = app
	c.Applications[coreapi.PlatformName] = coreapi.Application{
		Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"}, Version: "1.0.0", Digest: app.Digest,
	}
	policy := updaterapi.UpdatePolicy{Applications: []string{"welcome", "second"}, Track: updaterapi.UpdateTrack{Semver: "minor"}, Interval: "12h", Mode: "Notify"}
	c.UpdatePolicies = map[string]updaterapi.UpdatePolicy{
		"stable": policy,
		"platform": {
			Applications: []string{coreapi.PlatformName}, Track: updaterapi.UpdateTrack{Tag: "main"},
			Interval: "12h", Mode: "Automatic",
		},
	}
	if !distribution.Includes("updater") {
		if _, err := Split(c); err == nil {
			t.Fatal("accepted platform delegation without an updater")
		}
		return
	}
	files, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := Compile(files)
	if err != nil || !updaterapi.PlatformDelegated(loaded.UpdatePolicies) || loaded.Cluster.Operator.SelfUpdate || !reflect.DeepEqual(loaded.UpdatePolicies, c.UpdatePolicies) || loaded.Applications["welcome"].Digest != app.Digest {
		t.Fatal("failed to restore updater declarations", err)
	}
	if _, err := Declare(files, "UpdatePolicy", "overlap", policy); err == nil {
		t.Fatal("accepted overlapping update policies")
	}
	delete(c.Applications, "second")
	if _, err := Split(c); err == nil {
		t.Fatal("accepted missing application")
	}
}

func TestClusterRejectsUpdaterDelegation(t *testing.T) {
	_, files := splitFixture(t)
	original := files[RootFile]
	for _, setting := range []string{"true", "false"} {
		files[RootFile] = append(original, []byte("  updater: {platform: "+setting+"}\n")...)
		if _, err := Draft(files); err == nil || !strings.Contains(err.Error(), "unknown field in Cluster.spec") {
			t.Fatal("expected a rejected Cluster setting", err)
		}
	}
}

func TestUpdatePolicyValidation(t *testing.T) {
	_, files := splitFixture(t)
	const policy = `apiVersion: updater.chomage.dev/v1
kind: UpdatePolicy
metadata: {name: ordinary}
spec:
  applications: [welcome]
  track: {semver: "1.x"}
  interval: 12h
  mode: Automatic
`
	files["policy.yaml"] = []byte(policy)
	if !distribution.Includes("updater") {
		reject(t, files)
		return
	}
	if _, err := Compile(files); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{"updater.chomage.dev/v1", "chomage.dev/v1"},
		{"[welcome]", "[]"}, {"[welcome]", "[welcome, welcome]"}, {"1.x", "not-a-version"},
		{"1.x", "1.x || a b || 2.x"}, {"semver: \"1.x\"", "tag: latest, semver: minor"},
		{"12h", "0s"}, {"Automatic", "Review"}, {"semver: \"1.x\"", "tag: host/tag"},
		{"Automatic", "Automatic\n  allowPlatformUpdate: true"},
		{"Automatic", "Automatic\n  allowPlatformUpdate: false"},
	} {
		files["policy.yaml"] = []byte(strings.Replace(policy, change[0], change[1], 1))
		reject(t, files)
	}
}
