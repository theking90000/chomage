# Single-secret infrastructure recovery

An operator with a trusted copy of the instance repository and one independent
recovery secret can restore the credential files captured in the encrypted
snapshot. Keep a copy of the repository accessible after loss of the original
Git login. Credentials inside the snapshot cannot help fetch that first copy.

## Recovery choices

- `GenerateKey` creates a hybrid age identity. Keep its private text file outside
  Git and outside the profile it protects. Test a separately held copy before
  relying on it. `Identity` also accepts one native X25519 identity or one
  unencrypted OpenSSH Ed25519 private key. Use a dedicated key. Loading a key
  never consults SSH agents, plugins or ambient identities.
- `Passphrase` accepts a single line of UTF-8. Choose a long random passphrase.
  The length check requires 16 Unicode characters after trimming the ends.
  Actual derivation preserves all spaces. The input limit is 4096 bytes.
  Recovery uses the age scrypt profile at log₂ N = 18, with one recipient
  per snapshot. This takes roughly 256 MiB per derivation. Use private terminal
  input or a private descriptor. Avoid arguments, logs and environment values.

The operator layer supplies the same instance name to `Seal` and `Open`. In
key mode, `Recipient` derives the public recipient for a later snapshot.
Passphrase mode requires the recipient from `Passphrase`. Every seal uses
fresh randomness. Compare the authenticated file contents before deciding
whether an updated snapshot is needed.

## Trust and scope

The ciphertext in the instance's `Keyring.spec.encrypted` is age-armored YAML text. The encrypted archive uses [age v1.4.0](https://pkg.go.dev/filippo.io/age@v1.4.0)
and a compact JSON payload with `version`, `instance` and `files`. Version
`chomage/recovery/v1` uses the exact encoding produced by Go's
`encoding/json` for the envelope, including sorted file keys and base64 file
contents. `Open` authenticates the full age stream before parsing the payload.
It rejects unknown fields, duplicates and ambiguous encodings.

Keep the checkout and its revision trustworthy. Anyone who knows a public
recipient can encrypt a replacement snapshot to it. An old valid snapshot
can also be replayed. The caller must check repository provenance, the
expected instance, `authority.json`, cluster trust and certificate validity
before using restored credentials. The package treats credential contents as
opaque bytes. The envelope has no expiration of its own.

`Allowed` in [bundle.go](bundle.go) defines all accepted file names. Machine
installation documents, wipe instructions, local grants and the independent
recovery identity have no entry. Re-establish local permissions separately.
Capture the current credentials after rotation. Re-encrypting with a new
secret leaves earlier snapshots in Git history. Revoke exposed credentials
and rotate any affected trust material.

Cap input reads before passing data to this package. The limits are 64 KiB for
an identity, 1 MiB per credential, 2 MiB for all credential bytes and 4 MiB
for ciphertext. Empty profiles and empty credentials fail validation.

## Atomic restoration on Linux

Give `Install` an absolute, clean path outside the checkout. The final profile
directory must be absent for a fresh restore. Missing parents are created
privately. The immediate parent must belong to the operator and deny writes
to other users. Symlinks in the path are refused.

Installation writes a private staging directory, checks and syncs each file,
then publishes the directory with a single no-replace rename. A retry succeeds
when every requested credential is already identical in an owned 0700 profile
with single-link, owned 0400 or 0600 regular files. Unrelated local files stay
untouched. A partial or different profile requires a fresh destination.
An interrupted process can leave a private `.recovery-*` sibling. Later runs
never reuse it.

## Local verification

The Git drill uses synthetic credentials and a disposable bare repository.
It removes the original workspace, clones into an independent home, recovers
using the offline key, replays installation and compares each file digest.

```sh
go test -race ./integrations/recovery
go test -count=1 -run TestPassphraseRecovery ./integrations/recovery
CHOMAGE_TEST_AGE_CLI=1 go test -count=1 -run TestRecoveryFromIndependentGitClone ./integrations/recovery
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -exec qemu-aarch64-static ./integrations/recovery
```

The optional CLI check needs a hybrid-capable `age` executable. In short mode
the suite checks scrypt bounds and skips the three full-cost derivations.
