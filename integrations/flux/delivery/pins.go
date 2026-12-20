package delivery

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/release"
)

func (k client) chartPin(ctx context.Context, app intent.Application) (string, error) {
	r := k.config.Registries[app.Package.Registry]
	var user string
	var token []byte
	if ref := r.Credential; ref != "" {
		var ok bool
		user, token, ok = release.DecodeLogin(k.config, ref, k.registryAuth[ref])
		if !ok {
			return "", errors.New("missing or invalid registry pull credential")
		}
		defer clear(token)
	}
	return release.ChartPin(ctx, r, app, user, token)
}
