# ExternalDNS publication and recovery checks

The [operator test](operator/reconcile_test.go) exercises a simulated Kubernetes API. It checks read-only startup, Job creation, source revisions, interrupted creation, convergence, updates and withdrawal. A source acknowledgement alone leaves the record unverified. [Provider checks](operator/evidence/zone_test.go) reject foreign ownership, orphaned markers, missing markers and incorrect answers.

A local run exercised the generated container arguments with the [pinned ExternalDNS binary](chart/Chart.yaml), the verifier and simulated Kubernetes and provider APIs. The writer published A, AAAA, CNAME, TXT and SRV records. The verifier read back the answers and ownership markers. Withdrawing one of two A contributions preserved the other. Empty sources withdrew the final answers and markers. The fresh source revision check was tested separately.

These checks do not establish live provider behavior or cluster recovery. [#76](https://github.com/theking90000/chomage/issues/76) tracks that evidence.

## Live verification

Use an authorized test zone with a dedicated credential. Retain independent provider access and a backup. Confirm that the credential reaches only the approved zone and that no other process writes the same names.

1. Publish two contributions and check the complete provider set and its single ownership marker. Verify readiness and expiry against the live generation.
2. Change one value, then withdraw it. Check the surviving answer. Test drift and foreign ownership separately.
3. Interrupt publication and withdrawal. After restart, check that the controller reads the provider again and releases the finalizer only after the remaining union or final absence is verified.
4. Fence the old writer before recovery. Restore the installation ID, credentials and declarations. Check that a partial restore cannot delete surviving sets and that exact sets can be reconstructed without a provider write.

Live verification is still outstanding. The [ExternalDNS provider interface](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/provider/provider.go) does not guarantee atomic changes to answers and markers. Resolve any partial provider update before retrying cleanup.
