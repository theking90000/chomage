package main

import (
	"flag"

	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/runtimes/native"
)

func main() {
	path := flag.String("kubeconfig", "", "new kubeconfig path in a private session directory")
	flag.Parse()
	native.Serve(&resources.Reconciler{Kubeconfig: *path})
}
