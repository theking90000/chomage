package main

import (
	"github.com/theking90000/chomage/runtimes/wasm/guest"
	"github.com/theking90000/chomage/runtimes/wasm/testdata/probe"
)

func init() { guest.Register(&probe.Reconciler{}) }

func main() {}
