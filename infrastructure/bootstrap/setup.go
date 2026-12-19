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

func exportWireGuard(ctx context.Context, args []string, out io.Writer) error {
	const usage = "chomage export wireguard <member>"
	if len(args) == 1 && args[0] == "--help" || len(args) == 2 && args[0] == "wireguard" && args[1] == "--help" {
		fmt.Fprintln(out, "Usage\n  "+usage+"\nWrites an external NetworkMember's wg-quick configuration, including its private key, to stdout.")
		return nil
	}
	if len(args) != 2 || args[0] != "wireguard" || !intent.Name(args[1]) {
		return errors.New("use " + usage)
	}
	data, err := profile.WireGuardConfig(".", args[1])
	defer clear(data)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	n, err := out.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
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
