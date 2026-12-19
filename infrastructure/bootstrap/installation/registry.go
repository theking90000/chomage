package installation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/github"
)

func (t terminal) registryLogin(ctx context.Context, host string) (string, []byte, error) {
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
				fmt.Fprintln(t.out, "GitHub login unavailable. Run gh auth login later or continue manually.")
			} else if len(token) > 0 {
				fmt.Fprintln(t.out, "Using the read-only GHCR credential for "+user+".")
				return user, token, nil
			} else {
				fmt.Fprintln(t.out, "No dedicated pull token available for "+user+". Create one with only read:packages at", github.TokenURL)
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
