package source

import (
	"bytes"
	"encoding/json"

	"github.com/theking90000/chomage/configuration/intent"
)

// SameApplication compares the wire representation so a YAML integer and its JSON number
// compare equally, including inside arbitrary chart values.
func SameApplication(want, got intent.Application) bool {
	a, err := json.Marshal(want)
	if err != nil {
		return false
	}
	b, err := json.Marshal(got)
	return err == nil && bytes.Equal(a, b)
}
