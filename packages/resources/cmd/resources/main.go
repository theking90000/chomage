package main

import (
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/runtimes/native"
)

func main() { native.Serve(&resources.Reconciler{}) }
