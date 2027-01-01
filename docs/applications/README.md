# Applications

Applications extend a cluster independently. Installing [DNS](dns/README.md), for example, makes Domain and DNSBinding declarations available. A Domain selects an existing zone. A DNSBinding specifies what to publish there. Changing a record leaves the installation unchanged.

## Addresses and traffic

| Application | Capability | Integration |
| --- | --- | --- |
| [Edge](edge/README.md) | Track selected addresses on machines | DNS and Ingress can follow the same group. |
| [DNS](dns/README.md) | Publish records at a provider | Fixed records work independently of Edge. |
| [Certs](certs/README.md) | Issue and renew TLS certificates | Uses DNS for domain validation. |
| [Ingress](ingress/README.md) | Route HTTP and HTTPS to Services | Uses Edge and can request DNS records and certificates. |

## Application data

[Storage](storage/README.md) keeps files on a local disk. [Portable Storage](portable-storage/README.md) combines local storage with recovery through [Backup](backup/README.md). Backup also saves individual filesystem claims and restores a selected snapshot to a new claim. [Remote Storage](remote-storage/README.md) mounts external directories.

## Automation and metrics

[GitWatch](git-watch/README.md) prompts Flux to refresh after a push. [Git Editor](git-editor.md) gives trusted applications write access to Git. [Auto Updater](auto-updater.md) uses that access to update selected packages. [Metrics Server](metrics-server.md) supplies CPU and memory measurements for autoscaling.

## Install an application

Run `chomage add edge` in your cluster repository to select a chart and review the resulting commit. The helper resolves the selected tag to a digest. You can also declare the same installation directly.

For the CLI path, publish the reviewed commit to the [tracked branch](../init-example.md#sync-from-git). The Package reports `status.ready: true` for the current generation when the release is ready. Some helpers, including Edge and DNS, offer resource configuration when you run them again after declaring the Package. This second use configures the installed application.

## Declare a Package in YAML

A [Repository](../resources/packages.chomage.dev/package.md) describes where to find charts. Reuse it across installations. Each Package selects one chart and pins its exact content. In all examples, replace the digest placeholder with the chart's OCI manifest digest. You can obtain it with `oras resolve ghcr.io/theking90000/chomage/charts/edge:main` for Edge, substituting the chart name for other applications.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Repository
metadata:
  name: official
spec:
  url: oci://ghcr.io/theking90000/chomage/charts
---
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: edge
spec:
  repositoryRef: {name: official}
  chart: edge
  digest: "sha256:<64 hexadecimal characters>"
```

Application pages use this same `official` repository. Optional installation settings go under `spec.values`. The published chart supplies its image unless you override `image`.

Publish the declarations in the same way or run `chomage-k8s` to publish the Package. Use branch synchronization for the application's own resources. Allow the application to install its API first. Flux retries declarations that arrive before their resource types. A retained resource definition alone provides no application behavior after uninstall.

## Upgrade or roll back

Changing a tag in the registry leaves a pinned installation unchanged. Commit the new digest and compatible values to upgrade. Check schema compatibility and data migrations before reverting to an older digest. Existing custom resource definitions can survive upgrades unchanged.

## Remove an application

Review the application's data retention and cleanup requirements first. Retire its resources while the application can still process them. Then remove the Package from the synchronized branch. **Flux can uninstall the release**, including the operator if you remove its Package. Keep Flux running through cleanup. [Workstation-only publication](../resources/packages.chomage.dev/package.md#flux) has different removal semantics.
