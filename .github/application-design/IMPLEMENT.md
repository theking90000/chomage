# Implement an Application from an approved design

> Implement the proposal in `.github/application-design/<name>.md` and move it to `applications/<name>/DESIGN.md`. Follow this guide, verify the lifecycle and open a ready-for-review PR scoped to `applications/<name>/`.

The [design template](TEMPLATE.md) and this guide stay here. [#78](https://github.com/theking90000/chomage/issues/78) tracks independent delivery. The issues below describe the contracts being introduced. Verify support in the intended release before relying on a capability.

## 1. Trace one installation

Publishing an official chart makes it available. Approving a [Registry](../../docs/resources/core/registry.md) trusts its repository prefix. Declaring an [Application](../../docs/resources/core/application.md) in instance Git selects a release for installation. Reuse an approved Registry when possible.

For example, with an approved Registry named `chomage`, the proposed DNS installation would need only this Application declaration. The version is illustrative. [#77](https://github.com/theking90000/chomage/issues/77) tracks implementation.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: dns
spec:
  package:
    registry: chomage
    name: charts/dns
  version: 1.0.0
```

DNS bundles ExternalDNS and owns its version, configuration, upgrades and removal. Users supply their zones, records, credentials and any required approvals. With only the Registry present, no DNS controller, writer or DNS-specific grant should appear.

Leave `distribution/applications.txt` and `distribution/components.json` unchanged. The [distribution](../../distribution/README.md) selects components that Flux installs with the platform. An official, independently installable chart has its own release lifecycle.

## 2. Check the boundary before coding

Read the design, [ownership matrix](../OWNERSHIP.md) and public contracts of the dependencies named in the design. Trace one handwritten example through validation, editing, Flux sync, admission, reconciliation, verification and withdrawal. Identify who writes each field, who can cause the effect and what proves safe removal.

For a missing runtime dependency, report the blocker on the affected resource and continue independent work. For a missing platform guarantee, link the prerequisite issue in the design, name the affected behavior and define a test for it. Keep shared changes in a separate PR. Never weaken the guarantee or add a special case to another Application.

For [DNS](../../applications/dns/DESIGN.md), follow the independent packaging and validation requirements in [#77](https://github.com/theking90000/chomage/issues/77). Keep publication disabled until [#76](https://github.com/theking90000/chomage/issues/76) demonstrates fresh evidence of provider ownership, exact answers and withdrawal, plus safe startup after cluster loss.

## 3. Keep the implementation together

Create only the parts the design needs under `applications/<name>/`. The [HTTP example](../../applications/http/README.md) demonstrates the current independent chart path.

| Relative path | Responsibility |
| --- | --- |
| `DESIGN.md`, `README.md` | Design decisions, status and contributor guidance |
| `docs/README.md`, `docs/resources/*.md`, `examples/` | Intended public behavior, resource references, installation, ownership, diagnosis, recovery and safe removal |
| `chart/Chart.yaml`, `chart/values.yaml`, `chart/templates/` | Versioned package, installation choices, pinned workloads and dependencies |
| `chart/crds/*.yaml` | One supported namespaced public definition per file, with structural schema and status where applicable |
| `release.json` | Opt into the official [publication workflow](../RELEASING.md) and declare local image inputs or a manual release policy |
| `go.mod`, `go.sum` | Independent module and dependency pins for Go Applications |
| `api/`, `plan/`, `operator/` | Public types, domain decisions and reconciliation |
| `*_test.go`, `chart-tests/`, `testdata/` | Domain, reconciliation and rendered package tests |

Keep image build inputs and release metadata local. Independent chart and image publication is tracked in [#69](https://github.com/theking90000/chomage/issues/69). Verify local artifacts and report any remaining publication steps. Avoid registering package names in shared workflows.

The [website](../../website/README.md#documentation) discovers user pages from `docs/README.md`, including relative links to resource references and other guides. A design and a contributor README alone stay out of the public catalog. Document which resources the Application owns and how to retire them locally. Update the shared ownership matrix only when a shared responsibility changes. No central index edit is needed.

For Go code, use released public dependencies and test from the module with `GOWORK=off go test ./...`. Verify a copy builds outside the checkout. Avoid parent workspace requirements, relative replacements and imports of controller internals. [#70](https://github.com/theking90000/chomage/issues/70) tracks standalone builds and validation. Chart-only packages need no Go scaffolding.

## 4. Implement the public contract

Treat the documented outcomes as acceptance criteria for every Application. When editing user documentation, preserve the author’s wording and emphasis wherever possible.

Check examples against the public schema and verify each outcome independently during implementation. If the schema rejects an intended value or the reconciler cannot produce a documented effect, preserve the contract. Record the gap in `DESIGN.md`, link the engineering issue and specify the check that will prove the fix. Report partial delivery in the PR. Narrowing the contract requires an explicit design decision.

### Declarations and validation

Use group, kind and name for declaration identity. Check live UIDs for ownership. Independent publishers can use eligible groups they control. The [catalog](../../configuration/catalog/schema.go) reserves `chomage.dev` and platform groups even when their components are absent. An unused single-label subgroup such as `dns.chomage.dev` needs explicit [Registry delegation](https://github.com/theking90000/chomage/issues/71) to the publishing chart. An ordinary Registry approval is insufficient.

Put structural checks in the CRD. Exercise [offline validation](../../docs/cli/validate.md) with and without local schemas, including deferred checks. Verify editor behavior against established definitions. Local schemas confer no authority. Flux installs definitions from the release digest and retains them on withdrawal. Check that one commit can introduce both the provider and its declarations.

Make domain decisions once in the Application using current observations. For example, DNS combines all authorized claims and detects conflicts before changing a record set. The CLI and editor need no DNS imports, validation plugins or extra rule language. Passing schema validation cannot establish provider readiness.

### Derived objects and access

Keep durable choices in instance Git. Reconstruct generated children through the Kubernetes API. Avoid per-kind Git exclusion logic. Enforce ownership and authority where writes take effect. For example, a DNSEndpoint in the ordinary declaration namespace must have no effect on a writer watching a dedicated source namespace. [#75](https://github.com/theking90000/chomage/issues/75) tracks approved upstream definitions and scoped writers. Never relax protected API groups to install a dependency.

Keep shared placement by default. When the chart needs its own runtime identity, publish `chomage.dev/isolated: 'true'` on the OCI manifest. A nonempty `chomage.dev/runtime-rules` request already requires isolation. Keep those declaration reads within the [Registry’s approved rules](../../docs/resources/core/registry.md#runtime-access).

Start with the existing isolated provider grants for observing its definitions and reporting status. Describe additional access using native Kubernetes RBAC rules, including the subject, namespace, API groups, resources, subresources and verbs. Keep Git editing separate. [#72](https://github.com/theking90000/chomage/issues/72) tracks package requests, administrator approval and UID-specific enforcement. Verify that upgrades cannot expand authority silently and a replacement cannot inherit grants.

RBAC authorizes a patch to a resource. If only a finalizer may change, require admission to protect the other fields or leave that write disabled. Avoid a second permission language or chart-installed self-grants.

### Credentials

Separate encrypted storage from access to plaintext. Use [master-only opaque Keys](https://github.com/theking90000/chomage/issues/73) for binary credentials. Keep provider formats in the Application. Check the [Key contract](../../docs/resources/core/key.md) for [restricted delivery](https://github.com/theking90000/chomage/issues/74). A reference to a Key never authorizes release of its contents.

Identify who decrypts, who consumes and who can change the consuming workload or mount the same Secret. Test substitution, rotation, withdrawal and recovery. Keep observers limited to non-secret evidence. Use existing mechanisms when sufficient. A new binding resource needs an independent lifecycle and an owner that enforces the decision.

### Reconciliation

Read all relevant contributors and dependencies before planning. Distinguish known absence from failed observation. Compare desired state with owned effects, recheck preconditions and apply conditional differences. After conflicts or uncertain writes, read again. Verify outcomes before reporting readiness. Watch dependency and status changes, account for drift and expire stale evidence.

For DNS, test two records contributing to one set. Removing one preserves the other. Removing the last requires proof of external absence. Losing access preserves the request. An accepted DNSEndpoint alone proves neither publication nor withdrawal.

## 5. Verify and open the PR

- Run focused checks, lint and render the chart, package it locally and inspect the archive. Check CRDs, image pins, identities and rendered privileges.
- Test creation, change, drift, conflicting claims, interrupted writes, identity replacement, deletion and recovery. A converged second pass writes nothing. Incomplete observations must never trigger cleanup.
- Cover late dependencies, upgrades and removal. Document which effects need cleanup while the controller and credentials still exist. Identify retained data and definitions.
- Review the full diff. Keep implementation, tests, ownership notes and user documentation inside the Application. Link any separate platform prerequisites. Check that another publisher could build the directory and an instance could install, upgrade and retire it without rebuilding the CLI, editing another Application or shipping a platform bundle.
- When authorized to open a PR, use a short descriptive branch, commit coherent changes, check workflow triggers before pushing and open it ready for review. Include the installation example, effects, privileges, checks run and outstanding integration evidence. Keep publication, promotion and live testing separate.

Use `Implement <name>` when the designed behavior is implemented. If a missing contract prevents a required effect, identify the delivered subset in the title and describe the blocker. Distinguish local tests from a verified rollout.
