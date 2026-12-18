package profile

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"reflect"

	"github.com/theking90000/chomage/integrations/recovery"
)

// UsePassword converts a verified, key-protected instance in place. Use only
// the authenticated contents of the old archive. Nothing from a workstation
// profile can be silently added or substituted during conversion.
func UsePassword(ctx context.Context, root string) (bool, error) {
	guard, err := lock(root)
	if err != nil {
		return false, err
	}
	defer guard.Close()
	if err = ctx.Err(); err != nil {
		return false, err
	}
	c, err := config(root)
	if err != nil {
		return false, err
	}
	path := filepath.Join(root, bundle)
	before, err := read(path, recovery.MaxCiphertext, false)
	if err != nil {
		return false, errors.New("expected an existing encrypted recovery bundle")
	}
	protected := bytes.HasPrefix(before, []byte("age-encryption.org/v1\n-> scrypt "))
	mode := "key"
	if protected {
		mode = "passphrase"
	}
	_, files, err := unlock(root, c, mode, false)
	if err != nil {
		return false, err
	}
	defer wipe(files)
	if protected {
		return false, nil
	}
	next, err := keys(root, c.Cluster.Name, "passphrase", true)
	if err != nil {
		return false, err
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	after, err := read(path, recovery.MaxCiphertext, false)
	current, ce := config(root)
	if err != nil || ce != nil || !bytes.Equal(before, after) || !reflect.DeepEqual(c, current) {
		return false, errors.New("the instance changed during conversion, keep the current checkout and retry")
	}
	// persist encrypts, independently opens and compares every entry before
	// replacing the ciphertext with a single rename. Keep the old key intact.
	if err = persist(root, c, next, files); err != nil {
		return false, err
	}
	stored, err := read(path, recovery.MaxCiphertext, false)
	if err != nil {
		return true, errors.New("unable to read back the updated bundle, preserve the previous revision")
	}
	actual, err := recovery.Open(c.Cluster.Name, stored, next.identity)
	defer wipe(actual)
	if err != nil || !maps.EqualFunc(files, actual, bytes.Equal) {
		return true, errors.New("unable to confirm all stored entries, preserve the previous revision")
	}
	return true, nil
}
