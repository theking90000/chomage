# GatewayClass CRD

The [Ingress Package](README.md) installs one cluster-scoped GatewayClass
named `chomage`. Helm manages this declaration for you.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: chomage
spec:
  controllerName: ingress.chomage.dev/controller
```

Check `kubectl get gatewayclass chomage -o yaml` for `Accepted=True`.
This confirms the controller recognizes the class. To check a specific
Edge, inspect its [Gateway](gateway.md).

Ingress uses the class as the Kubernetes owner of generated Gateways,
DNSBindings and automatic Certificates. Deleting the class can remove
all of those resources.

[API definition](https://github.com/kubernetes-sigs/gateway-api/blob/v1.6.2/config/crd/standard/gateway.networking.k8s.io_gatewayclasses.yaml)
