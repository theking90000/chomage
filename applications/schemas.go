// Package applications embeds the API definitions shipped with Applications.
package applications

import "embed"

// The distribution selects which Applications supply instance APIs.
//
//go:embed */crds/*.yaml
var Schemas embed.FS
