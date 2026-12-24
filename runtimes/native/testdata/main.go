package main

import (
	"github.com/theking90000/chomage/runtimes/native"
	"github.com/theking90000/chomage/runtimes/native/testdata/probe"
)

func main() { native.Serve(&probe.Reconciler{}) }
