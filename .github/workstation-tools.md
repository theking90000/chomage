# Workstation tools from source

Use Git, Make and Go 1.27 with a checkout of the revision you want to test. Build both binaries from that revision. From the project root, run

```sh
make build TARGETS='./cmd/chomage ./distribution/chomage-k8s'
export PATH="$PWD/bin:$PATH"
chomage --help
chomage-k8s -h
```

The PATH change lasts for this shell. Change to a directory outside the source checkout before [creating a cluster repository](../docs/setup.md).
