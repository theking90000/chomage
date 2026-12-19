package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/scaffold"
)

func initialize(ctx context.Context, args []string, out, errOut io.Writer) error {
	return scaffold.Initialize(ctx, args, os.Stdin, out, errOut)
}

func recoverProfile(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 1 || args[0] != "check" {
		return errors.New("use chomage recovery check")
	}
	files, err := intent.ReadFiles(".")
	if err != nil {
		return err
	}
	c, err := files.Draft()
	if err != nil {
		return err
	}
	s, err := profile.OpenDesired(ctx, ".", c)
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Fprintln(out, "Verified encrypted identities, signers and credentials offline.")
	s.Hint(out)
	return nil
}
