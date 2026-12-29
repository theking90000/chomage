# Access and backups

Losing your laptop and losing your server are different problems. Prepare for both while you still have access.

## What should I keep?

| Keep an independent copy of | What it lets you recover |
| --- | --- |
| Your private Git repository, including recent commits | The description of your machines, network and cluster |
| Your decryption keys and any passphrases needed to unlock them | Access to encrypted credentials |
| Your hosting account and recovery codes | Access to the machine's console if its network fails |
| Cluster backups and the original keys needed to read them | Saved cluster state |
| Each service's data and settings | The photos, documents or databases the service holds |

Keep copies somewhere you can reach if the entire cluster is offline. Test that you can read them. Chomage does not make these backups for you.

## How are keys protected?

A [Credential](../resources/credentials.chomage.dev/credential.md) holds an encrypted value, such as a private network key. An [Identity](../resources/credentials.chomage.dev/identity.md) holds a key that can unlock credentials. You can protect that identity with a passphrase.

Anyone who can read an unprotected identity can use it. Keep the passphrase separate from the repository. Treat access to the cluster's signing keys as administrative access.

## If you lose your computer

Recover a trusted copy of your setup and check that you can unlock the original credentials. Check the server names and addresses before using [Chomage on your computer](../distributions.md#from-your-computer) again. A newly generated key cannot unlock values encrypted only for the lost key.

## If you lose a server

Find out whether the machine is offline or its disk is actually lost. Check the provider's console and identify surviving copies of the data. A failed connection alone tells you very little.

For example, you can set up a new server and install the photo service again. You still need a backup to get your family photos back. Keep the original credentials available throughout recovery.
