package instance

import (
	"maps"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
)

// List includes Keys. Authorize and filter the result before exposing it.
// A selected catalog omits pending declarations at other versions.
func List(files resources.Files, selected *catalog.Catalog) (map[resources.ResourceID]map[string]any, error) {
	if _, err := Draft(files); err != nil {
		return nil, err
	}
	return transactions.List(reader, files, selected)
}

// Transact validates both ends of a Git edit. Intermediate declarations can
// have unresolved references. Stage changes by replacing whole byte slices.
func Transact(files resources.Files, stage func(resources.Files) error) (resources.Files, Config, error) {
	before, err := Draft(files)
	if err != nil {
		return nil, Config{}, err
	}
	next := maps.Clone(files)
	if err := stage(next); err != nil {
		return nil, Config{}, err
	}
	c, err := Draft(next)
	if err != nil {
		return nil, Config{}, err
	}
	if err := coreapi.ValidateApplicationChanges(before.Applications, c.Applications); err != nil {
		return nil, Config{}, err
	}
	return next, c, nil
}

// Prepare requires observed schemas for the resources being
// changed. The rest of the checkout can still contain pending APIs.
func Prepare(files resources.Files, ops []transactions.Operation, selected *catalog.Catalog) (resources.Files, error) {
	var edited map[resources.ResourceID]bool
	next, c, err := Transact(files, func(f resources.Files) error {
		var err error
		edited, err = transactions.Stage(reader, f, selected, ops)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := c.ValidateExternalEdits(selected, edited); err != nil {
		return nil, err
	}
	return next, nil
}

// Stage applies operations within an open Transact callback. This lets CLI
// editors combine spec patches with typed declarations before validation.
func Stage(f resources.Files, ops ...transactions.Operation) error {
	_, err := transactions.Stage(reader, f, distribution.Catalog(), ops)
	return err
}
