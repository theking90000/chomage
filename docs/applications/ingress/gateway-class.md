# GatewayClass CRD migration

Current [Ingress](README.md) releases use an Edge parent directly.
You no longer need a GatewayClass for Chomage.

[Migrate your Gateway parents](gateway.md) before switching controllers.
Removing the old `chomage` GatewayClass can trigger garbage collection of
its dependent resources before Ingress recreates them. Check DNSBindings,
automatic Certificates and FirewallRules during the upgrade.

Helm retains previously installed CRDs. Other controllers may still use
the GatewayClass and Gateway APIs.
