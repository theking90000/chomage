# Deploy the dashboard

[console.yaml](console.yaml) selects an isolated Application. Replace the sample registry, package and synthetic OCI digests with verified artifacts before use. The dashboard chart and image are published independently of the platform.

An editor grant can give the console read access to selected resources.

```yaml
apiVersion: chomage.dev/v1
kind: Permission
metadata:
  name: console-read
spec:
  application: console
  rules:
    - apiGroups: [editor.chomage.dev]
      resources: [applications, clusters, machines, registries]
      verbs: [list]
```

Review and run bootstrap to prepare the dedicated namespace and apply the grant for the live Application UID. Open the console through a [private port forward](../chart/README.md).

For editing, set `spec.values.editing: true` and review additional [Permission](../../../docs/resources/editor/permission.md) rules. Patching an application needs `get` and `patch` on `applications`. Creating one requires `create`. Named groups additionally need the corresponding verb on `applications/namespace` with the group in `resourceNames`. Grant only the intended resources. The editor grant authorizes changing deployed code, even when the dashboard UI presents a narrower form.
