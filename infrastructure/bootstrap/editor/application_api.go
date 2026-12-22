package editor

import (
	"context"
	"errors"
	"fmt"

	editing "github.com/theking90000/chomage/configuration/editor"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/flux/release"
)

func (t form) applicationAPI(ctx context.Context, files intent.Files, c intent.Config, keys *profile.Session) error {
	name, err := t.ask(ctx, "Application name")
	if err != nil {
		return err
	}
	app, ok := c.Applications[name]
	if !ok || name == intent.PlatformName {
		return errors.New("expected a declared ordinary Application")
	}
	version, err := t.askDefault(ctx, "Chart version", app.Version)
	if err != nil {
		return err
	}
	if !intent.ValidApplication(name, app.Package, version) {
		return errors.New("expected an exact chart version")
	}
	if version != app.Version {
		app.Version, app.Digest = version, ""
	}
	registry := c.Registries[app.Package.Registry]
	var user string
	var token []byte
	if registry.Credential != "" {
		user, token, err = keys.PullLogin(app.Package.Registry)
		defer clear(token)
		if err != nil {
			return err
		}
	}
	repository, _ := registry.Path(app.Package)
	fmt.Fprintln(t.Out, "Reading chart definitions from", repository, app.Version)
	api, err := release.ChartAPI(ctx, registry, app, user, token)
	if err != nil {
		return err
	}
	fmt.Fprintln(t.Out, "Review the cluster-wide API definitions. Run chomage after publishing to install them.")
	return stageApplicationAPI(files, name, app.Version, api)
}

// Stage both sides of the pin in the same reviewed transaction, including on
// upgrades. Replacing just one would leave the instance impossible to validate.
func stageApplicationAPI(files intent.Files, name, version string, api intent.ApplicationAPI) error {
	path, err := files.Lookup("ApplicationAPI", name)
	if err != nil {
		return err
	}
	pin := editing.Operation{Op: "patch", Group: intent.CoreGroup, Kind: "Application", Name: name,
		Patch: map[string]any{"version": version, "digest": api.Digest}}
	spec := map[string]any{"repository": api.Repository, "digest": api.Digest, "definitions": api.Definitions}
	definition := editing.Operation{Group: intent.CoreGroup, Kind: "ApplicationAPI", Name: name}
	if path == "" {
		definition.Op, definition.Spec = "create", spec
	} else {
		definition.Op, definition.Patch = "patch", spec
	}
	return editing.Stage(files, pin, definition)
}
