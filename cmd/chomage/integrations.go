package main

import (
	"maps"
	"slices"
)

type integration struct {
	Add    func(*wizard) error
	Doctor func(*wizard) error
}

// Integrations check their prerequisites in the checkout, independent of run order.
var integrations = map[string]integration{
	"operator":   {Add: addOperator, Doctor: doctorOperator},
	"git-editor": {Add: addGitEditor, Doctor: doctorGitEditor},
}

func integrationNames() []string { return slices.Sorted(maps.Keys(integrations)) }
