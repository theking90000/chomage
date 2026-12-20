package release

import (
	"context"
	"errors"
	"net/http"
	"time"

	"golang.org/x/mod/semver"

	"github.com/theking90000/chomage/configuration/intent"
)

const helmLayer = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"

// ChartPin resolves only the requested version. Pin the verified manifest,
// not its layer or the mutable version tag.
func ChartPin(ctx context.Context, r intent.Registry, app intent.Application, user string, token []byte) (string, error) {
	path, ok := r.Path(app.Package)
	if !ok || len(app.Version) > 128 || semver.Canonical("v"+app.Version) != "v"+app.Version {
		return "", errors.New("expected a declared chart and an exact version")
	}
	if r.Credential != "" && (user == "" || len(token) == 0) || r.Credential == "" && (user != "" || len(token) != 0) {
		return "", errors.New("chart login does not match the declared Registry")
	}
	repo, err := pullRepository(r.Host(), path, user, token, http.DefaultTransport)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	digest, m, err := manifest(ctx, repo, app.Version)
	if err != nil {
		return "", failure(ctx, err, "verify chart "+path+":"+app.Version)
	}
	if m.SchemaVersion != 2 || m.Config.MediaType != "application/vnd.cncf.helm.config.v1+json" || !intent.Digest(m.Config.Digest.String()) || m.Config.Size <= 0 {
		return "", errors.New("expected an OCI Helm chart manifest")
	}
	charts := 0
	for _, layer := range m.Layers {
		if layer.MediaType == helmLayer {
			if !intent.Digest(layer.Digest.String()) || layer.Size <= 0 {
				return "", errors.New("invalid Helm chart layer")
			}
			charts++
		}
	}
	if charts != 1 {
		return "", errors.New("expected one Helm chart layer")
	}
	return digest, ctx.Err()
}
