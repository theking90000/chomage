package main

import (
	"os"

	"github.com/theking90000/chomage/runtimes/native"
	"github.com/theking90000/chomage/runtimes/native/testdata/probe"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "environment" {
		native.ServeWithEnvironment[probe.Environment](&probe.Reconciler{})
		return
	}
	native.Serve(&probe.Reconciler{})
}
