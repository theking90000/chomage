package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"
)

type command struct {
	out, errOut io.Writer
	start       time.Time
	path        string
	fixture     string
	replace     string
	validate    bool
	schemas     string
	planOnly    bool
	verbose     bool
	debug       bool
	json        bool
}

func (cmd *command) parse(args []string) error {
	fs := flag.NewFlagSet("chomage", flag.ContinueOnError)
	fs.SetOutput(cmd.errOut)
	fs.Usage = func() {
		fmt.Fprintln(cmd.errOut, "Usage\n  chomage init [directory] [options]\n  chomage create machine|network|networkmember|clustermember|clusteraccess|kubernetesaccess|registry|updatepolicy\n  chomage [options]\n  chomage kubectl <args...>\n  chomage talosctl <args...>\n  chomage export wireguard <member>\n  chomage export kubeconfig <name>\n  chomage watch relays <network> --probe-namespace <namespace>\n  chomage watch wireguard <interface> <export-file>\n  chomage recovery check\n\nReconciliation reads committed main and never writes to Git.\nSet CHOMAGE_PASSPHRASE to skip password entry.\nUse init --help or create --help for details.")
		fs.PrintDefaults()
	}
	fs.StringVar(&cmd.path, "config", ".", "instance directory or individual YAML stream for offline use")
	fs.StringVar(&cmd.fixture, "offline", "", "synthetic JSON observation, no network or writes")
	fs.Func("replace-control-plane", "explicitly replace a fenced, failed voter by Machine `name` after review", func(name string) error {
		if name == "" || cmd.replace != "" {
			return errors.New("specify exactly one failed Machine")
		}
		cmd.replace = name
		return nil
	})
	fs.BoolVar(&cmd.validate, "validate", false, "check declarations and installation versions offline (exit 3 for unsupported versions)")
	fs.StringVar(&cmd.schemas, "schemas", "", "with --validate, check external resources against a local CRD file or directory")
	fs.BoolVar(&cmd.planOnly, "plan", false, "observe and plan without publishing or applying changes")
	fs.BoolVar(&cmd.verbose, "v", false, "show reconciliation steps and elapsed time on stderr")
	fs.BoolVar(&cmd.debug, "vv", false, "also show individual resources, verification steps and Kubernetes HTTP counts")
	fs.BoolVar(&cmd.json, "json", false, "JSON report without hardware identifiers")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if cmd.schemas != "" && !cmd.validate {
		err := errors.New("--schemas requires --validate")
		fmt.Fprintln(cmd.errOut, err)
		return err
	}
	if fs.NArg() != 0 || cmd.validate && cmd.fixture != "" || (cmd.planOnly || cmd.replace != "") && (cmd.validate || cmd.fixture != "") {
		err := errors.New("incompatible options or unexpected argument")
		fmt.Fprintln(cmd.errOut, err)
		return err
	}
	return nil
}

func (cmd command) step(label string) {
	if cmd.verbose || cmd.debug {
		fmt.Fprintf(cmd.errOut, "[%8.3fs] %s\n", time.Since(cmd.start).Seconds(), label)
	}
}

func (cmd command) detail(label string) {
	if cmd.debug {
		cmd.step(label)
	}
}
