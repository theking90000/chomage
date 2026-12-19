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

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/profile"
	"github.com/theking90000/chomage/infrastructure/networking/management"
)

// This is an explicit operator command. It never invokes installation,
// reconciliation, Git publication or a workstation's default context.
func platformClient(ctx context.Context, tool string, args []string, out, errOut io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(errOut, "Client stopped,", err); return 1 }
	if len(args) == 0 {
		fmt.Fprintf(errOut, "Usage\n  chomage %s <native arguments...>\nRun from your private instance checkout.\n", tool)
		return 2
	}
	files, err := intent.ReadFiles(".")
	if err != nil {
		return fail(err)
	}
	c, err := files.Draft()
	if err != nil {
		return fail(err)
	}
	session, err := profile.OpenDesired(ctx, ".", c)
	if err != nil {
		return fail(err)
	}
	defer session.Close()
	c, err = session.Bootstrap(ctx)
	if err != nil {
		return fail(err)
	}
	ctx, stop, err := management.Open(ctx, c, session)
	if err != nil {
		return fail(err)
	}
	defer stop()
	port := uint16(50000)
	if tool == "kubectl" {
		port = 6443
	}
	gateway, err := management.Select(ctx, c, port)
	if err != nil {
		return fail(err)
	}
	c, err = session.SelectGateway(ctx, gateway)
	if err != nil {
		return fail(err)
	}
	credential, err := session.ClientFile(c, tool)
	if err != nil {
		return fail(err)
	}
	defer credential.Close()
	executable, variable := "talosctl", "TALOSCONFIG"
	if tool == "kubectl" {
		executable, variable = "kubectl-1.37", "KUBECONFIG"
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return fail(fmt.Errorf("required client %s is unavailable", executable))
	}
	home, err := session.Scratch()
	if err != nil {
		return fail(err)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, out, errOut
	cmd.ExtraFiles = []*os.File{credential}
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = management.Environment(ctx, []string{
		"HOME=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C", "TERM=" + os.Getenv("TERM"), variable + "=/proc/self/fd/3",
	})
	if err = cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode()
		}
		if ctx.Err() != nil {
			return 130
		}
		return fail(errors.New("could not run the platform client"))
	}
	return 0
}
