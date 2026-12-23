# DNS

Manage DNS records declaratively in Chomage. A [DNSZone](resources/dns-zone.md) identifies an existing hosted zone and the credential to use. For each [DNSRecord](resources/dns-record.md), Chomage selects the matching zone and maintains the combined set of values for that name and type.

## Set up DNS

1. Add the [Registry mapping](../examples/registry.yaml) to delegate `dns.chomage.dev` to `charts/dns`.
2. Create an encrypted opaque [Key](../../../docs/resources/core/key.md) for your DNS provider’s credentials scoped to your existing zone.
3. Adapt the [two-address example](../examples/dns.yaml) to your instance. It declares an isolated `dns` Application, a zone and two records. Run `uuidgen -r` once and use the result for `spec.values.installationID` on the Application.
4. Commit the declarations, push to `main` and run `chomage`. Review the requested approvals. Approve delivery of the Key to the DNS Application separately.

## Change and verify records

To replace one of the two website addresses, edit `spec.value` on the corresponding DNSRecord and commit to `main`. Chomage replaces that address and keeps the other one.

Check `Ready=True` on the DNSRecord. When `status.observedGeneration` matches `metadata.generation` and `status.verifiedUntil` is still in the future, Chomage has verified the current set of records it owns at the provider.

## Remove records or recover an installation

Delete a DNSRecord from Git to withdraw its value. Chomage removes the value when no other declaration requests it. To retire DNS, withdraw the records first and keep the Application, zone and credential available until cleanup finishes. The hosted zone remains with your DNS provider.

Keep the same `installationID` when recovering the installation so Chomage can recognize the records it owns.
