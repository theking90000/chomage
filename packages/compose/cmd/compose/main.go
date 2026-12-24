// Command compose runs a fixed list of child executables with the same environment.
package main

import (
	"encoding/json"
	"os"

	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/runtimes/native"
)

func main() {
	var group compose.Group
	for _, path := range os.Args[1:] {
		child := native.New(path)
		defer child.Destroy()
		group = append(group, child)
	}
	native.ServeWithEnvironment[json.RawMessage](group)
}
