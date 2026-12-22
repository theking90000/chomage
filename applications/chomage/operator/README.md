# Running the Chomage operator

The [operator chart](chart/templates/deployment.yaml) runs the Application and Permission controllers together. The Network controller runs in a separate Deployment with its own ServiceAccount. See [Chomage operator](../../../docs/components/operator.md) for what each reconciles.

On port 8081, `/livez` checks process health and `/readyz` checks that all required watch caches have synchronized. Each Pod exposes reconciliation metrics on `127.0.0.1:8080/metrics`.

For a retry, check the controller, namespace, resource name, `err.operation` and `err.reason`. For example, `read-helmrelease` with `Forbidden` points to the controller’s read permissions. The operator omits server messages and submitted values from retry diagnostics.
