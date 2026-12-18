package profile

import (
	"context"
	"errors"
	"reflect"

	"github.com/theking90000/chomage/configuration/intent"
)

// OpenRuntime unlocks the existing Key resources once for a fully bound platform.
// The callback authorizes only temporary replacements for expired clients.
// No files are projected until Runtime. Always close a successful session.
func OpenRuntime(ctx context.Context, root string, c intent.Config, authorize func(Reissued) bool) (session *Session, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	current, err := config(root)
	if err != nil || !reflect.DeepEqual(current, c) {
		return nil, errors.New("the bound configuration differs from the checkout")
	}

	// Open rejects expired clients and wipes the unlocked archive. Split its
	// custody and client checks here so recovery never needs a second prompt.
	box, files, err := openArchive(root, c, "", false)
	if err != nil {
		return nil, err
	}
	defer func() {
		if session == nil {
			wipe(files)
		}
	}()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if len(files["talosconfig"]) == 0 || len(files["kubeconfig"]) == 0 {
		return nil, errors.New("the Key resources must contain both platform clients")
	}
	if validateClients(c, files) != nil {
		if _, err = renewClients(ctx, c, files, authorize); err != nil {
			return nil, err
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	// A runtime session cannot seal installation checkpoints, even if a
	// caller subsequently passes it a configuration with waiting workers.
	box.recipient = nil
	return &Session{box: box, files: files, cluster: c.Cluster.Name}, nil
}
