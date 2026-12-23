# ExternalDNS publication and recovery checks

The [operator test](operator/reconcile_test.go) uses a simulated Kubernetes API and provider. It checks interruption, source recovery, drift repair, ownership conflicts, a superseded update and verified withdrawal.

The [provider test](operator/webhook/webhook_test.go) runs the ExternalDNS executable from the [pinned image](Containerfile) against its in-memory provider. Set `EXTERNAL_DNS_TEST_BINARY` to the absolute path of that executable and run `GOWORK=off go test -count=1 ./operator/webhook`. It creates, updates and withdraws A, AAAA, CNAME, TXT and SRV sets with their ownership markers.

## Live verification

Use an authorized test zone with a dedicated credential. Retain independent provider access and a backup. Confirm that the credential reaches only the approved zone and that no other process writes the same names.

1. Publish two contributions and check the complete provider set and its single ownership marker. Verify readiness and expiry against the live generation.
2. Change one value, then withdraw it. Check the surviving answer. Test drift and foreign ownership separately.
3. Interrupt publication and withdrawal. After restart, check that the controller reads the provider again and releases the finalizer only after the remaining union or final absence is verified.
4. Fence the old writer before recovery. Restore the installation ID, credentials and declarations. Check that a partial restore cannot delete surviving sets and that exact sets can be reconstructed without a provider write.

Live verification is still outstanding. The [ExternalDNS provider interface](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/provider/provider.go) does not guarantee atomic changes to answers and markers. Resolve any partial provider update before retrying cleanup.
