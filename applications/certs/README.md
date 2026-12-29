# Certs

See [installation and permissions](../../docs/applications/certs/README.md)
and the [Certificate API](../../docs/applications/certs/certificate.md).
The controller watches requests, Domains and cert-manager Certificates.
Every minute it also reads fresh state to recover from missed events.
The same image runs the upstream cert-manager webhook server in a separate
Deployment. It creates one DNSBinding per normalized TXT name and value,
and guards deletion with ownership, UID and resource version checks.

The chart bundles the [cert-manager v1.21.1 release manifest](https://github.com/cert-manager/cert-manager/releases/download/v1.21.1/cert-manager.yaml).
Keep the upstream file byte-for-byte intact. When updating it, verify the
release asset digest and update the filename and SHA-256 pin in
`chart/templates/cert-manager.yaml`. The chart retains the cert-manager
namespace to preserve account Secrets on uninstall.

The controller reconciles the chart's issuer and certificate declarations
through the Kubernetes API. The runner retries missing APIs and webhook
errors. The solver APIService owns these resources for garbage collection.

From the repository root:

```sh
go test ./applications/certs/... ./applications/dns/... ./cmd/chomage
docker build -t certs:test -f applications/certs/Dockerfile .
helm lint applications/certs/chart --strict --set image=certs:test,email=admin@example.com
helm template certs applications/certs/chart \
  --namespace chomage-system --set image=certs:test,email=admin@example.com
```

CI also uses SOURCE=prebuilt with one certs binary per architecture.
For an integration check use a disposable public zone and staging account.
Start without cert-manager and declare Package/certs as in the guide. Request the apex
and wildcard together. Verify the TLS Secret, inspect Challenge events
and confirm temporary bindings and owned TXT values disappear. Check that the controller
does not rewrite unchanged resources. Delete the owned cert-manager
Certificate to test recovery. Delete the parent to check garbage collection.
