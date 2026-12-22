# Chomage

Chomage is a GitOps tool for managing infrastructure. Its resources are versioned as YAML files in a private Git repository.

Chomage’s [components](applications/README.md) work together to reconcile the system’s current state with its desired state. Controllers in the Kubernetes cluster reconcile resources continuously. The CLI applies privileged changes on demand.

Each release of the [Chomage distribution](concepts/distribution.md) bundles compatible versions of the applications and their resource definitions.

## Two ways to interact with Chomage

- [CLI](cli/README.md) — Set up your infrastructure, inspect its current state and apply privileged changes.
- [Resources](resources/README.md) — Declare the desired state of your infrastructure in YAML.
