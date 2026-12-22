package editor

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/term"
	"os"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/github"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/integrations/flux/release"
)

func (t form) registry(ctx context.Context, files resources.Files, c instance.Config, keys *profile.Session) error {
	name, err := t.askDefault(ctx, "Registry name", soleName(c.Registries))
	if err != nil {
		return err
	}
	r, existing := c.Registries[name]
	if !existing {
		r.Repository, err = t.askDefault(ctx, "Registry repository prefix", distribution.DefaultRegistry)
		if err != nil {
			return err
		}
	}
	if !r.Valid() || !coreapi.Name(name) {
		return errors.New("invalid Registry name or repository prefix")
	}
	_, pinned := c.Applications[coreapi.PlatformName]
	fmt.Fprintln(t.Out, "Registry repository", r.Repository)
	var user string
	var token []byte
	stored := r.Credential != ""
	if !stored {
		user, token, err = t.registryLogin(ctx, r.Host())
		defer clear(token)
		if err != nil {
			return err
		}
		if user == "" {
			if !pinned {
				fmt.Fprintln(t.Out, c.DeliveryPrerequisites())
			}
			if existing {
				return nil
			}
			_, err = instance.StageDeclaration(files, distribution.ID("Registry", name), r)
			return err
		}
		r.Credential = name + "-pull"
		if err = keys.AddRegistryCredential(files, name, r, user, token); err != nil {
			return err
		}
	}
	if pinned {
		return nil
	}
	discover, err := t.optIn(ctx, "Look for the first Chomage release in this registry?")
	if err != nil || !discover {
		return err
	}
	if stored {
		user, token, err = keys.PullLogin(name)
		defer clear(token)
		if err != nil {
			return err
		}
	}
	pkg := coreapi.Package{Registry: name, Name: "releases/chomage"}
	path, ok := r.Path(pkg)
	if !ok {
		return errors.New("invalid initial Chomage release path")
	}
	fmt.Fprintln(t.Out, "Looking for the first Chomage release in", path)
	app, err := release.Discover(ctx, r, pkg, user, token)
	if err != nil {
		return err
	}
	return t.initialRelease(ctx, files, c, app)
}

func (t form) initialRelease(ctx context.Context, files resources.Files, c instance.Config, app coreapi.Application) error {
	if _, err := instance.StageDeclaration(files, distribution.ID("Application", coreapi.PlatformName), app); err != nil {
		return err
	}
	fmt.Fprintln(t.Out, "Selected Chomage", app.Version, app.Digest)
	if !distribution.Includes("updater") {
		return nil
	}
	create, err := t.optIn(ctx, "Create an UpdatePolicy to check for Chomage updates?")
	if err != nil || !create {
		return err
	}
	name := coreapi.PlatformName
	if _, exists := c.UpdatePolicies[name]; exists {
		name, err = t.ask(ctx, "UpdatePolicy name (chomage is already taken)")
		if err != nil {
			return err
		}
	}
	return t.updatePolicy(ctx, files, c, name, []string{coreapi.PlatformName})
}

func (t form) registryLogin(ctx context.Context, host string) (string, []byte, error) {
	if host == "ghcr.io" && github.Available() {
		answer, err := t.ask(ctx, "Use gh to create an encrypted GHCR pull credential for the cluster? Only a classic token limited to read:packages can be reused. [y/N]")
		if err != nil {
			return "", nil, err
		}
		if strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
			user, token, err := github.PullAccount(ctx)
			if ctx.Err() != nil {
				clear(token)
				return "", nil, ctx.Err()
			}
			if err != nil {
				fmt.Fprintln(t.Out, "GitHub login unavailable. Run gh auth login later or continue manually.")
			} else if len(token) > 0 {
				fmt.Fprintln(t.Out, "Using the read-only GHCR credential for "+user+".")
				return user, token, nil
			} else {
				fmt.Fprintln(t.Out, "No dedicated pull token available for "+user+". Create one with only read:packages at", github.TokenURL)
				token, err = readPullToken()
				if err != nil {
					return "", nil, err
				}
				if github.VerifyPullToken(ctx, token) != user {
					clear(token)
					return "", nil, errors.New("expected a valid classic token for " + user + " with only read:packages")
				}
				return user, token, nil
			}
		}
	}
	user, err := t.ask(ctx, "Pull username (blank for public packages)")
	if err != nil || user == "" {
		return "", nil, err
	}
	token, err := readPullToken()
	return user, token, err
}

func readPullToken() ([]byte, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, errors.New("a private terminal is required to read the pull token")
	}
	defer tty.Close()
	fmt.Fprint(tty, "Read-only registry token or password ")
	token, err := term.ReadPassword(int(tty.Fd()))
	fmt.Fprintln(tty)
	if err != nil {
		clear(token)
		return nil, errors.New("private registry input interrupted")
	}
	return token, nil
}
