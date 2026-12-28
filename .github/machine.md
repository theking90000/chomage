# Machine

A `Machine` names an existing physical or virtual machine in the inventory.
The operator owns the declaration. Machine reconciles only the
[CRD](../packages/machine/crds/machines.yaml).

```text
Machine reconciler ---- maintains ----> machines.chomage.dev
                                                |
                                         defines the schema
                                                |
                                                v
Operator -------------- declares -----> Machine "beacon"
```

The reconciler converges when the definition matches and the API serves it.
It never contacts a host or writes to individual Machines. Machines have no
status. Deleting a declaration leaves the host untouched.

## Optional provisioning access

Use `spec: {}` when only the name is needed. To describe an SSH connection,
supply `spec.provisioning.ssh`.

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: beacon
spec:
  provisioning:
    ssh:
      address: 127.0.0.1
      port: 2222
      user: debian
      key: beacon-ssh-1
      hostKey: <trusted SSH host public key>
```

`address` and `port` describe where the client connects. A forwarded port
can lead to a different address and port on the host. The defaults are
port `22` and user `root`. The required `key` names the client credential.
The optional `hostKey` is the independently trusted public key of the SSH server.
[TalosEnrollment](talos-enrollment.md#first-installation) also supports
first-use verification when this field is omitted.

Declaring access grants no permission to use it. SSH can disappear without
causing drift. Remove `provisioning` when the access details no longer apply.
