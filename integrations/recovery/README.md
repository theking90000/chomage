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
  Recovery uses the age scrypt profile at log₂ N = 18. Only the recovery
  index needs a derivation. This takes roughly 256 MiB. Use private terminal
  input or a private descriptor. Avoid arguments, logs and environment values.

## Key resources

The instance stores one YAML `Key` resource per identity. Each
`spec.encrypted` contains an armored [age](https://pkg.go.dev/filippo.io/age@v1.4.0)
message. Related SSH public and private files stay together. The Talos
signers, tokens and encryption secrets each have their own resource. Each
WireGuard identity has its own resource too.

The master secret opens the `recovery` Key. Its encrypted `chomage/keys/v1`
index contains the instance name, `authority.json`, any host pins and an
entry for every other Key. Each entry holds that resource's private age
X25519 wrapping identity and the SHA-256 digest of its ciphertext.

Pass the same instance name to `SealKeys` and `OpenKeys`. A nil `*Vault`
creates a fresh snapshot. `OpenKeys` authenticates the recovery index and
checks the exact inventory and all ciphertext digests before decrypting
credentials. It returns the complete files and a private in-memory `Vault`
only after checking the recovered partition against [parts.go](parts.go).
It rejects duplicate names, unknown fields and ambiguous encodings.

Resealing through that `Vault` preserves unchanged ciphertext. Each new
or changed role gets an independent random wrapping identity. The recovery
index always gets fresh ciphertext. Use `Recipient` in key mode or the
recipient from `Passphrase` in password mode.

## Trust and scope

Keep the checkout and its revision trustworthy. Anyone who knows a public
recipient can encrypt a replacement snapshot to it. An old valid snapshot
can also be replayed. The caller must check repository provenance, the
expected instance, `authority.json`, each displayed public key, cluster
trust and certificate validity before using restored credentials. The index
has no expiration of its own.

`Allowed` in [bundle.go](bundle.go) defines all accepted file names. Machine
installation documents, wipe instructions, local grants and the independent
recovery identity have no entry. Re-establish local permissions separately.
Changing the master secret leaves earlier snapshots in Git history.
An earlier secret can still recover everything in those revisions, including
unchanged credentials. Earlier wrapping identities cannot open later additions
or replacements. Revoke exposed credentials and rotate affected trust material.

Cap input reads before passing data to this package. The limits are 64 KiB for
an identity, 1 MiB per credential file, 2 MiB for all credential bytes,
4 MiB per binary age message and 8 MiB for all binary ciphertexts.
Recovery accepts up to 300 Keys and requires `authority.json` plus at
least one separately encrypted credential. Empty files fail validation.

## Atomic restoration on Linux

Select only the credentials required for the destination. Keep the signing
export out of ordinary client profiles. Give `Install` an absolute, clean path
outside the checkout. The final profile directory must be absent for a
fresh restore. Missing parents are created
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

The Git drill commits synthetic credentials as individual YAML Key files to
a disposable local repository. It removes the original workspace, clones
into an independent home, recovers using one offline key and checks every
file digest. It installs only the client profiles and repeats the installation.

```sh
go test -short -race ./integrations/recovery
go test -count=1 ./integrations/recovery
CHOMAGE_TEST_AGE_CLI=1 go test -count=1 -run TestRecoveryFromIndependentGitClone ./integrations/recovery
```

The optional CLI check uses a hybrid-capable `age` executable to decrypt
the recovery index and every other Key independently. Short mode checks
scrypt bounds and skips the three full-cost derivations and native Talos test.
