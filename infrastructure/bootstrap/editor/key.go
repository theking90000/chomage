package editor

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/term"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
)

func (t form) opaqueKey(ctx context.Context, files resources.Files, keys *profile.Session, in *os.File) (*resources.Resource[coreapi.Key], error) {
	if term.IsTerminal(int(in.Fd())) {
		return nil, errors.New("redirect binary input with chomage create key < /private/credential")
	}
	name, err := t.ask(ctx, "Opaque Key name (starting with opaque-)")
	if err != nil {
		return nil, err
	}
	if !coreapi.OpaqueKeyName(name) {
		return nil, errors.New("expected a DNS label starting with opaque-")
	}
	ring, err := instance.Keys(files)
	if err != nil {
		return nil, err
	}
	old, exists := ring[name]
	if exists && old.Type != "opaque" {
		return nil, errors.New("Key name already in use by another credential type")
	}
	value, err := io.ReadAll(io.LimitReader(in, profile.MaxOpaqueBytes+1))
	if err != nil {
		clear(value)
		return nil, errors.New("cannot read opaque credential from standard input")
	}
	key, err := keys.SealOpaque(name, value)
	clear(value)
	if err != nil || key == old {
		return nil, err
	}
	if !exists {
		_, err = instance.StageDeclaration(files, distribution.ID("Key", name), key)
		return nil, err
	}
	if err := review.Ask(ctx, t.Out, t.Line, "Rotate Key/"+name+"?"); err != nil {
		return nil, err
	}
	patch := transactions.Operation{Op: "patch", Group: coreapi.Group, Kind: "Key", Name: name, Patch: map[string]any{"encrypted": key.Encrypted}}
	if err = instance.Stage(files, patch); err != nil {
		return nil, err
	}
	rotation := distribution.NewResource("Key", name, key)
	return &rotation, nil
}
