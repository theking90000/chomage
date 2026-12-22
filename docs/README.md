# Chomage

Chomage is a GitOps tool for managing infrastructure. Its resources are versioned as YAML files in a private Git repository.

Chomage’s [applications](applications/README.md) and [integrations](integrations/README.md) work together to reconcile the system’s current state with its desired state. Controllers in the Kubernetes cluster reconcile resources continuously. The CLI applies privileged changes on demand.

The [Chomage distribution](concepts/distribution.md) brings together the applications and resource definitions that ship with each release.

## Two ways to interact with Chomage

- [CLI](cli/README.md) — Set up your infrastructure, inspect its current state and apply privileged changes.
- [Resources](resources/README.md) — Declare the desired state of your infrastructure in YAML.
