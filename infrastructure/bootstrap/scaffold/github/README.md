# GitHub deploy-key registration

Call `Register` only after a separate operator opt-in. Pass the canonical GitHub clone URL, the bytes of `flux.pub` and an in-memory token for an administrator of this private repository. Clear the token after the call. For a dashboard writer, require an additional explicit choice and supply the distinct `dashboard-writer.pub`. The helper reads no files and runs no subprocesses.

The fixed titles are `chomage-flux` for read-only access and `chomage-dashboard-writer` for write access. GitHub requires [repository administration write permission](https://docs.github.com/en/rest/deploy-keys/deploy-keys#create-a-deploy-key) to add a key. The helper uses direct HTTPS to `api.github.com`, checks the [repository identity and permissions](https://docs.github.com/en/rest/repos/repos#get-a-repository), refuses redirects and incomplete lists, and verifies each grant from a fresh list.

Report both result states even on failure. Registration is sequential. A confirmed grant stays in place if a later step fails. For an unconfirmed write, inspect the repository and retry with the same keys. Conflicting titles, identities or privileges require manual review. The helper never deletes a key or changes its permissions.
