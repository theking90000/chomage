# ExternalDNS publication and recovery checks

The [operator test](operator/reconcile_test.go) uses a simulated Kubernetes API and supplied observations. It checks interruption, convergence, updates and withdrawal. A source acknowledgement alone leaves the record unverified. Unknown provider state preserves the source and finalizer.

In a separate local check, the [pinned ExternalDNS image](chart/Chart.yaml) ran against a simulated Kubernetes list and watch with the in-memory provider. The writer used `--source=crd`, `--namespace=dns-source`, `--registry=txt`, `--txt-owner-id=chomage-test`, `--txt-prefix=_chomage-%{record_type}.`, `--policy=sync` and domain and zone filters for `example.org`. It created two A answers and the TXT marker, updated the set to one answer and deleted the remaining answer and marker on `spec.endpoints: []`. This check covered the upstream writer independently of the DNS controller.

Live publication remains disabled pending [#76](https://github.com/theking90000/chomage/issues/76). The controller needs fresh non-secret observations of the approved binding, provider ownership and withdrawal. The following checks require a separately authorized writer.

## Live verification

Use an authorized test zone with a dedicated credential. Retain independent provider access and a backup. Confirm that the credential reaches only the approved zone and that no other process writes the same names.

1. Publish two contributions and check the complete provider set and its single ownership marker. Verify readiness and expiry against the live generation.
2. Change one value, then withdraw it. Check the surviving answer. Test drift and foreign ownership separately.
3. Interrupt publication and withdrawal. After restart, check that the controller reads the provider again and releases the finalizer only after the remaining union or final absence is verified.
4. Fence the old writer before recovery. Restore the installation ID, credentials and declarations. Check that a partial restore cannot delete surviving sets and that exact sets can be reconstructed without a provider write.

Live verification is still outstanding. The [ExternalDNS provider interface](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/provider/provider.go) does not guarantee atomic changes to answers and markers. Resolve any partial provider update before retrying cleanup.
