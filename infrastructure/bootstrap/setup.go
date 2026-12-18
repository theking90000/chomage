package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/scaffold"
)

func initialize(ctx context.Context, args []string, out, errOut io.Writer) error {
	setup := func(ctx context.Context, dir, name, mode string, writer bool) error {
		err := profile.SetupWithWriter(ctx, dir, name, mode, writer)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return err
		}
		profile.Hint(out, name, mode)
		return nil
	}
	return scaffold.RunWithWriter(ctx, args, os.Stdin, out, errOut, setup)
}

const recoveryHelp = `Usage
  bootstrap recovery seal [--mode key|passphrase] [--include-platform] [--talos-secrets-stdin]
                          [--generate-writer dashboard-writer|git-writer]
  bootstrap recovery check
  bootstrap recovery restore

Seal imports only dedicated profile files and the optional Talos secrets export.
Check verifies the encrypted bundle offline. Restore installs the verified client
profile privately. Cluster signing keys stay encrypted. No operation pushes to Git.
`

func recoverProfile(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(out, recoveryHelp)
		return nil
	}
	restore := false
	switch args[0] {
	case "seal":
		var opts profile.Options
		fs := flag.NewFlagSet("seal", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.StringVar(&opts.Mode, "mode", "", "")
		fs.BoolVar(&opts.IncludePlatform, "include-platform", false, "")
		withSecrets := fs.Bool("talos-secrets-stdin", false, "")
		fs.StringVar(&opts.GenerateWriter, "generate-writer", "", "")
		if err := fs.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(out, recoveryHelp)
			return nil
		} else if err != nil || fs.NArg() != 0 {
			return errors.New("invalid seal options, use bootstrap recovery --help")
		}
		if *withSecrets {
			opts.Signers = os.Stdin
		}
		if err := profile.Seal(ctx, ".", opts); err != nil {
			return err
		}
		fmt.Fprintln(out, "Verified encrypted recovery bundle and public SOPS policy. Commit both to the private instance.")
		return nil
	case "restore":
		restore = true
	case "check":
	default:
		return errors.New("expected recovery seal, check or restore")
	}
	if len(args) != 1 {
		return errors.New("use bootstrap recovery --help")
	}
	s, err := profile.Check(".", restore)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Verified recovery bundle · platform profiles %t · cluster signers %t · Flux SSH %t · dashboard writer %t · publisher %t\n", s.Platform, s.Signers, s.Flux, s.Dashboard, s.Publisher)
	if restore {
		fmt.Fprintln(out, "Private profile ready. Signing keys remain encrypted. No write approvals restored.")
	}
	return nil
}
