# Cryptography

[Cryptography](../packages/cryptography/cryptography.go) is a Go library
with two functions. It uses [age](https://pkg.go.dev/filippo.io/age)
directly.

```text
bytes    + age.Recipient(s) ---> Encrypt ---> binary age file
age file + age.Identity(s)  ---> Decrypt ---> original bytes
```

The caller supplies the keys. Each recipient can decrypt the file with
its matching identity. The caller decides what the bytes mean and clears
the plaintext after use.

Plaintext is limited to 128 KiB and ciphertext to 256 KiB. Both functions
return the complete result or an error with no output.
