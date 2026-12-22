package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/bootstrap/scaffold"
	"github.com/theking90000/chomage/integrations/flux/delivery"
)

func initialize(ctx context.Context, args []string, out, errOut io.Writer) error {
	return scaffold.Initialize(ctx, args, os.Stdin, out, errOut)
}

func exportConfig(ctx context.Context, args []string, out io.Writer) error {
	const usage = "chomage export wireguard <member> | chomage export kubeconfig <name>"
	if len(args) == 1 && args[0] == "--help" || len(args) == 2 && args[1] == "--help" && (args[0] == "wireguard" || args[0] == "kubeconfig") {
		_, err := fmt.Fprintln(out, "Usage\n  "+usage+"\nWrites a private wg-quick configuration or a 24-hour KubernetesAccess kubeconfig to stdout. Both include private keys. Run chomage before exporting a kubeconfig.")
		return err
	}
	if len(args) != 2 || !coreapi.Name(args[1]) {
		return errors.New("use " + usage)
	}
	var data []byte
	var err error
	name := args[1]
	switch args[0] {
	case "wireguard":
		data, err = profile.WireGuardConfig(".", name)
	case "kubeconfig":
		err = withPlatform(ctx, 6443, func(ctx context.Context, c instance.Config, session *profile.Session) error {
			if _, ok := c.KubernetesAccess[name]; !ok {
				return fmt.Errorf("KubernetesAccess %s not found in the instance checkout", name)
			}
			api, err := session.KubernetesClient(c)
			if err != nil {
				return err
			}
			defer api.Close()
			uid, err := delivery.VerifyKubernetesAccess(ctx, c, name, api)
			if err != nil {
				return err
			}
			data, err = session.UserConfig(ctx, c, name, uid)
			return err
		})
	default:
		return errors.New("use " + usage)
	}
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
	files, err := resources.ReadFiles(".")
	if err != nil {
		return err
	}
	c, err := instance.Draft(files)
	if err != nil {
		return err
	}
	s, err := profile.OpenDesired(ctx, ".", c)
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Fprintln(out, "Verified the identities, signers and credentials required by this distribution offline.")
	s.Hint(out)
	return nil
}
