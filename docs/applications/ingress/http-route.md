# HTTPRoute CRD

After [installing Ingress](README.md), commit this route alongside the
`web` Service in namespace `apps`. It sends requests for `www.example.com`
to Service port 80 through the [Edge](../edge/edge.md) `internet`.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: web
  namespace: apps
spec:
  parentRefs:
    - group: edge.chomage.dev
      kind: Edge
      name: internet
  hostnames: [www.example.com]
  rules:
    - backendRefs:
        - name: web
          port: 80
```

Keep the route in the Service namespace. The Edge is cluster-scoped, so
omit `parentRefs[].namespace` and `sectionName`. The optional parent `port` selects the HTTP listener (default 80). TCP 443 is reserved for HTTPS. The [host port restrictions](README.md#listener-conflicts) also apply. If you omit `group` and `kind`, Gateway API
defaults to a Gateway and Chomage ignores the route. See the
[Gateway migration guide](gateway.md) for older manifests.

## DNS and HTTPS

By default, Ingress requests DNS publication and redirects HTTP to HTTPS.
To serve plain HTTP with externally managed DNS, add these annotations
under `metadata`. Each setting works independently.

```yaml
annotations:
  ingress.chomage.dev/dns: "false"
  ingress.chomage.dev/https: "false"
```

Disabling DNS publication only skips the route's address records. Automatic
HTTPS still uses DNS-01 challenges through Certs. To reuse a wildcard
certificate, see [ReferenceGrant](reference-grant.md).

## Routing rules

This implementation supports one Edge per route, explicit hostnames
(including leftmost wildcards), HTTP request matches and weighted
TCP Service references with numeric Service ports. A Service in another
namespace requires a ReferenceGrant in that namespace. Routes can share
a hostname when they agree on the Edge, HTTP port, DNS and HTTPS settings.
The oldest compatible claim takes precedence for identical matches.
Unsupported matches or filters prevent backend routing.
If a backend cannot be resolved, its share of traffic receives HTTP 500.
Other backends keep their weights and unrelated paths continue routing.
Use Service `internalTrafficPolicy: Local` to restrict forwarding to ready
endpoints on the receiving node. Schedule the workload independently.

## Shared hostnames

The oldest valid claim sets the Edge, HTTP port, DNS and HTTPS policy. Incompatible claims fail with `HostnameConflict` for the whole route. A missing Edge retains its claim. For compatible routes, exact paths take precedence over longer non-root prefixes, then regular expressions and the root fallback. Method, header and query specificity break ties before creation time, namespace, name and rule order.

An identical match belongs to one winner. A route that loses every match reports `MatchConflict`. Other matches on a partially overlapping route remain active.

## HTTPRoute filters

Filters in `spec.rules[].filters` apply to the whole rule. Filters in
`spec.rules[].backendRefs[].filters` apply only when Envoy selects that
backend. Each filter type may appear once per list.

| Filter | Rule-level | Backend-level |
| --- | --- | --- |
| `RequestHeaderModifier` | yes | yes |
| `ResponseHeaderModifier` | yes | yes |
| `URLRewrite` hostname | yes | yes |
| `URLRewrite` path | yes | no |
| `RequestRedirect` | yes | no |
| `RequestMirror` | no | no |
| `CORS` | no | no |
| `ExtensionRef` | no | no |
| `ExternalAuth` (experimental) | no | no |

Header modifiers can set, add or remove headers. A hostname rewrite keeps
the selected Service. Redirects can change the scheme, hostname, port or
path. The default status is 302. Other supported codes are 301, 303, 307
and 308.

Redirects omit standard HTTP and HTTPS ports. A wildcard redirect keeps
the request hostname and ignores any client-supplied port. Explicit
nonstandard destination ports are preserved.

Use one action per header name, ignoring case. To change the request Host,
use `urlRewrite.hostname`. Both path filters preserve query strings.
`ReplaceFullPath` replaces the whole path. `ReplacePrefixMatch` requires
one `PathPrefix` match and keeps the remaining path elements.

For example, this rule forwards `/api/users?page=1` as `/users?page=1`.

```yaml
rules:
  - matches:
      - path: {type: PathPrefix, value: /api}
    filters:
      - type: URLRewrite
        urlRewrite:
          path: {type: ReplacePrefixMatch, replacePrefixMatch: /}
    backendRefs:
      - name: web
        port: 80
```

Omit `backendRefs` and `URLRewrite` on a redirect rule. When automatic HTTPS
is enabled, the HTTP listener redirects to HTTPS before rule filters run.

For example, these backend references set `X-Canary` only on requests
sent to `web-canary`. The two Services share the same rule.

```yaml
backendRefs:
  - name: web
    port: 80
    weight: 90
  - name: web-canary
    port: 80
    weight: 10
    filters:
      - type: RequestHeaderModifier
        requestHeaderModifier:
          set:
            - name: X-Canary
              value: "true"
```

## Check the route

Inspect
`status.parents` for `ingress.chomage.dev/controller`.

| Condition | What to check when false |
| --- | --- |
| `Accepted` | Check the Edge name and parent fields, hostname conflicts and supported rules. |
| `ResolvedRefs` | Check the Service and its numeric TCP port. Inspect EndpointSlices for ready targets. |
| `Programmed` | Check the Edge addresses, backend and TLS conditions, and Envoy connectivity. |
| `DNSReady` | Inspect the [DNSBinding](../dns/dns-binding.md) and its publication status. |
| `TLSReady` | Inspect the [Certificate](../certs/certificate.md), Secret and any cross-namespace permissions. |

If the controller has no entry in `status.parents`, check the parent group
and kind first. For example,
`HTTPRoute apps/web Accepted=NoMatchingParent` means the controller
could not find the referenced Edge.
An ignored legacy Gateway parent gets a separate warning and does not
block reconciliation.

[API definition](../../../applications/ingress/chart/crds/gateway.networking.k8s.io_httproutes.yaml)

## Request matching

CONNECT is unsupported because it requires a dedicated tunnel configuration.

A match can combine a path, HTTP method, exact header values and exact query
parameter values. All conditions in one match must hold. Separate entries in
`matches` are alternatives. Header names ignore case. Query names and values
are case-sensitive. The first occurrence of each name in a match wins.

Exact paths win over prefixes, then longer prefixes win. Ties favor a method
match, then more headers, then more query parameters, then declaration order.

## Timeouts

Set `rules[].timeouts.request` for the overall request and
`rules[].timeouts.backendRequest` for one upstream attempt. For example,
`timeouts: {request: 10s, backendRequest: 1500ms}` gives the backend 1.5 seconds.
An omitted or zero duration disables that deadline. A nonzero request limit
must be at least as long as the backend limit.

The request timer starts after Envoy receives the full request body. The
backend timer starts when the upstream stream opens, including upload time.
Both cover the response. Before response headers arrive, expiry during an
upload returns HTTP 408 and expiry after the upload returns HTTP 504.

### Regular expressions

Set `type: RegularExpression` on a path, header or query parameter to match
the entire value with Envoy RE2. For example, `/items/[0-9]+` matches
`/items/42` and excludes `/items/42/edit`. Paths exclude the query string.
Header and query names remain literal.

Path priority is exact, longest non-root prefix, regular expression, then
the root prefix. Regex ties use method, header count, query count and rule
order. Prefix replacement still requires a PathPrefix match.

Ingress validates a conservative subset of RE2 before publishing shared
listeners. It accounts for repetitions, UTF-8 bytes and character ranges.
Use ASCII ranges such as `[a-z]` or negated classes such as `[^/]`.
Complex Unicode classes and expressions near Envoy's 100-instruction
limit may be rejected with `UnsupportedValue` even if Envoy accepts them.
