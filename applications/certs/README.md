# Certs

See [installation and permissions](../../docs/applications/certs/README.md)
and the [Certificate API](../../docs/applications/certs/certificate.md).
The controller watches requests, Domains and cert-manager Certificates.
Every minute it also reads fresh state to recover from missed events.
The same image runs the upstream cert-manager webhook server in a separate
Deployment. It creates one DNSBinding per normalized TXT name and value,
and guards deletion with ownership, UID and resource version checks.

From the repository root:

```sh
go test ./applications/certs/... ./cmd/chomage
docker build -t certs:test -f applications/certs/Dockerfile .
helm lint applications/certs/chart --strict --set image=certs:test,email=admin@example.com
helm template certs applications/certs/chart --include-crds \
  --namespace chomage-system --set image=certs:test,email=admin@example.com
```

CI also uses SOURCE=prebuilt with one certs binary per architecture.
For an integration check use a disposable public zone and staging account.
Install the prerequisites and chart as in the guide. Request the apex
and wildcard together. Verify the TLS Secret, inspect Challenge events
and confirm temporary bindings disappear. Check that the controller
does not rewrite unchanged resources. Delete the owned cert-manager
Certificate to test recovery. Delete the parent to check garbage collection.
