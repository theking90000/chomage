package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/networking/management"
	"github.com/theking90000/chomage/integrations/host"
)

// This is an explicit operator command. It never invokes installation,
// reconciliation, Git publication or a workstation's default context.
func platformClient(ctx context.Context, tool string, args []string, out, errOut io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(errOut, "Client stopped,", err); return 1 }
	if len(args) == 0 {
		fmt.Fprintf(errOut, "Usage\n  chomage %s <native arguments...>\nRun from your private instance checkout.\n", tool)
		return 2
	}
	port := uint16(50000)
	if tool == "kubectl" {
		port = 6443
	}
	err := withPlatform(ctx, port, func(ctx context.Context, c instance.Config, session *profile.Session) error {
		return runNative(ctx, tool, args, out, errOut, c, session)
	})
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode()
		}
		if ctx.Err() != nil {
			return 130
		}
		return fail(err)
	}
	return 0
}

// Clients and exports use the same authenticated private endpoint selection.
func withPlatform(ctx context.Context, port uint16, use func(context.Context, instance.Config, *profile.Session) error) error {
	files, err := resources.ReadFiles(".")
	if err != nil {
		return err
	}
	c, err := instance.Draft(files)
	if err != nil {
		return err
	}
	session, err := profile.OpenDesired(ctx, ".", c)
	if err != nil {
		return err
	}
	defer session.Close()
	c, err = session.Bootstrap(ctx)
	if err != nil {
		return err
	}
	ctx, stop, err := management.Open(ctx, c, session)
	if err != nil {
		return err
	}
	defer stop()
	gateway, err := management.Select(ctx, c, port)
	if err != nil {
		return err
	}
	c, err = session.SelectGateway(ctx, gateway)
	if err != nil {
		return err
	}
	return use(ctx, c, session)
}

func runNative(ctx context.Context, tool string, args []string, out, errOut io.Writer, c instance.Config, session *profile.Session) error {
	credential, err := session.ClientFile(c, tool)
	if err != nil {
		return err
	}
	defer credential.Close()
	executable, variable := "talosctl", "TALOSCONFIG"
	if tool == "kubectl" {
		executable, variable = "kubectl-1.37", "KUBECONFIG"
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return fmt.Errorf("required client %s is unavailable", executable)
	}
	home, err := session.Scratch()
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, out, errOut
	cmd.ExtraFiles = []*os.File{credential}
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = management.Environment(ctx, []string{
		"HOME=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C", "TERM=" + os.Getenv("TERM"), variable + "=" + host.ChildFile,
	})
	return cmd.Run()
}
