# Implement the Kubernetes RBAC package

Read the [design](../kubernetes-rbac.md) and [Authorization](../authorization.md). This
guide specifies the proposed behavior. All resource names in examples are illustrative.

## Deliverable

Build a reconciler that maintains
**one namespaced Role and one RoleBinding for each distinct authorized right of one workload identity**.
Run a separately protected validating webhook for the writes. A trusted setup authority
provisions the boundaries below. Keep all three authorities separate.

The writer and webhook share pure Go functions for normalization, comparison and the
authorization decision. Each obtains its own trusted inputs. Neither asks the other for
permission. The webhook never trusts the writer’s rendering of a Grant.

- Keep Base and the process runtime unchanged. The writer implements the existing
  single-pass `base.Reconciler` contract. Only its entry point handles native
  serialization.
- Use `k8s.io/api`, `apimachinery` and `client-go` at the repository’s matching versions.
  Use typed RBAC v1 objects, admission v1 and admissionregistration v1. Use the existing
  Resources environment to read the inventory. Use a distinct, narrowly authenticated
  client for each authority. On an established cluster, Resources and the target may be
  the same API.
- Host the webhook as an ordinary TLS service. Its serving identity, CA trust and workload
  placement are maintained independently of the RBAC writer. Running these two components
  with interchangeable credentials defeats the design.
- An authenticated, disposable CRD inventory can carry plans and examples. It does not
  provide native RBAC enforcement. Without a verified target, authority or gate, report
  the unmet prerequisite and do not write. Never default to ambient cluster administrator
  credentials.

## One end-to-end case

A trusted rule covers present and future releases from a particular publisher listing the
resources of their own assigned APIs in `data`. A package requests a list of Reports. The
provider verifies the release, its assignment to the Reports API and its exclusive runtime
identity. Authorization can derive this read even when the API group was unknown at
bootstrap.

The writer creates a Role. Only after a fresh read confirms that exact Role can the writer
create the binding. The webhook verifies each write independently. A subsequent list is
authorized by the Kubernetes API server using its native authorizers. Changes in package
eligibility are invisible to native RBAC until the resulting binding changes.

## Inputs and ownership

The writer consumes the following protected inputs through Resources. Only the last two
rows concern managed target objects.

| Input | Authoritative source | Required check |
|---|---|---|
| Current approvals | Independently trusted approval authority | Correct trust scope, authentic, fresh, protected against rollback |
| Request | Authorized publisher of the workload’s requests | Exact recipient and capability requested for this release |
| Recipient assignment | Trusted workload owner | One current protected assignment of verified code, one exclusive ServiceAccount |
| API assignment | Trusted API owner | Exact namespace, API identity, scope, endpoints, allowed effects and publisher assignment |
| Applicable relationships | Verifiers selected by the standing rule | Source, subject, relation, object, version and validity all match |
| Role | RBAC writer under admission | One allowed rule and exact ownership evidence |
| RoleBinding | Same writer under admission | One intended subject and exact reference to the verified Role |

### Exchange contract

The following is this integration’s convention for consuming the generic
[relationship contract](../authorization.md#verify-a-relationship). Do not invent a
package scanner, package registry client, second approval database or new user-authored
RBAC policy.

1. Enumerate current request observations of the form
   `(principal, resources.chomage.dev/v1/requests, capability)`. The authority managing
   that principal authenticates and publishes the request as a handoff for that recipient.
   Its mere presence supplies no grant. A request must be bound to the same code and
   configuration as the workload assignment.
2. Resolve `principal` to a protected workload assignment. It contains the opaque
   principal reference, cluster reference, ServiceAccount namespace, name and UID,
   verified release reference and verification inputs. For the first run, establish the
   protected assignment before running code. Only an independently enforced deployment
   boundary may attest that a specific release can use this account.
3. Resolve the requested target through the current protected API assignment. Require
   confirmed registration, namespaced scope, protected assignment reference and namespace
   UID. A new custom API must be established and served under the approved group and
   plural. The issuer must control the assignment across replacement. Existence of a CRD
   is insufficient.
4. For this example the proof must connect **this principal to this capability**. Require
   both a verified origin for the principal and a trusted assertion that this principal is
   assigned the API in the requested capability. Two packages from the same Registry
   cannot claim each other’s API merely by sharing an origin. This join belongs to the
   domain verifier. The checker only matches verified facts.
5. Check the proposed handoff for the intended recipient using
   `Check(principal, capability, evidence)`. The trusted assignment authenticates the
   proposed subject before startup. It supplies no runtime credential. Kubernetes
   authenticates the actual caller on use. The Kubernetes writer is separately authorized
   to maintain the pair. Never substitute its identity, a sync process or the admission
   webhook for the recipient.

The workload and API owners can publish independently protected facts alongside their own
resources. The adapters must expose opaque identifiers and the current verified values
above. Consumer code must work with a test verifier without importing an Applications
implementation. Read the witness facts again before a write. A label, a saved Grant or an
unsigned status value proves nothing.

### Establish the first assignment

Here is one concrete way to obtain the protected facts below. The API owner applies these
rules. The writer and webhook consume its verified observations. The owner can be supplied
independently of the RBAC package.

1. Trusted setup delegates an exclusive group allocation to a verified catalog. For this
   fixture the catalog binds each product to one unique, immutable DNS label. The approved
   mapping assigns the product with label `reports` the exact group `reports.example`.
   Derive the group from the catalog’s protected identity binding. A chart cannot choose
   its label or prove ownership by spelling the group. No per-product bootstrap decision
   is needed.
2. The API owner independently verifies the selected artifact, allocated product,
   requested endpoint and current catalog binding. Require one authoritative assignment.
   Conflicting signed allocations block both candidates. A second product claiming the
   first product’s group cannot qualify even if it arrives first.
3. Reserve the exact cluster and group for that product with a conditional create in the
   protected assignment inventory. On conflict read the winner and verify the binding. For
   a new endpoint, verify that no existing definition, alternate API provider or surviving
   access conflicts. Never adopt an existing endpoint without prior protected ownership
   evidence. Unknown inventory stops the change.
4. A separately authorized definition owner establishes the approved namespaced API. The
   API owner checks the live definition identity, served versions, full read effects and
   target namespace UID. Bind those facts to the protected assignment, here `api-9`. An
   interrupted registration remains reserved. Re-observe the same assignment and endpoint
   before proceeding.
5. The assignment owner verifies that the protected workload `p-7` belongs to that product
   and that the full grantable ceiling is safe. For this example the approved readers may
   see **all** stored report data and metadata in the assigned collection. Verify the
   approved data boundary and who can populate it. A schema cannot establish
   confidentiality by itself. Only then attest the exact `P` to `C` relationship. The
   scope verifier independently checks that C fits the approved family.

The allocation above illustrates one verifier’s contract. Do not implement the catalog or
allocation algorithm in the RBAC writer. If the deployment cannot protect these facts,
leave access blocked. On transfer, retire the old assignment and all obsolete rights
before allowing a replacement as described below.

### Worked decision

In this fixture let `P` be principal `p-7` and `C` the exact capability below. The
standing read rule accepts a single use-only recipient. The first observation supplies
intent. The other three must all be checked in the same decision.

| Verified by | Subject | Relation | Object |
|---|---|---|---|
| Request publisher | P | `resources.chomage.dev/v1/requests` | C |
| Release verifier | P | `applications.example/fromRegistry` | `trusted-registry` |
| API assignment owner | P | `apis.example/assigned` | C |
| Trusted scope verifier | C | `access.example/memberOf` | `data-collection-reads` |

The scope verifier confirms the cluster, `data` namespace, namespaced API identity and
complete collection read semantics. The assignment owner verifies this recipient’s claim
to the exact endpoint. Its assertion covers the safety of the principal’s combined
authority for that assignment. Bind it to the full independently approved ceiling and the
current identity. The writer and webhook must both read that assertion through Resources.
A changed ceiling or assignment invalidates it. Supply these verifiers and relation
identifiers through the approved rule. No registry relation is built into the RBAC
compiler. All observations must be current and tied to the same protected assignment.
Omitting the third line would grant access across packages sharing that Registry.

### Exact capability

Use an action identifier owned by Resources and a typed target. This is the normalized
value checked on **both** sides, including during deletion.

```yaml
action: resources.chomage.dev/v1/list
target:
  cluster: primary
  namespace: data
  group: reports.example
  resource: reports
```

The cluster reference denotes one trusted cluster identity, never a URL chosen by the
requester. The object keys are exact, case-sensitive strings. Use the actual plural and
API group. The optional target keys are `subresource` and `name`. Omit them when absent.
Reject unknown keys, empty strings, lists, wildcards, patterns, slash-encoded paths and
noncanonical identifiers. Validate names using the relevant Kubernetes validation
routines. Reject unresolvable aliases.

The package supports the following deliberately small mapping for independently approved,
namespaced data APIs. The version in the action names the contract. Kubernetes RBAC itself
selects **every served version** of the API resource.

| Action suffix | Target | Generated restriction |
|---|---|---|
| `get` | Main resource or its `status` subresource | Optional single `name` |
| `list`, `watch` | Main collection | Whole collection in this namespace |
| `create` | Main collection | Entire create operation |
| `update`, `patch` | Main resource or its `status` subresource | Optional single `name` |
| `delete` | Main resource | Optional single `name` |

For each row, use exactly the action suffix as the verb. Join the verified plural and
subresource with one slash when present. A name restriction matches every incarnation with
that name. Accept it only if the approval covers that meaning. Never add verbs or
subresources as a convenience. This package declines filtered lists and watches, including
the special case of an exact `metadata.name` selector supported by Kubernetes. A client
needing multiple requests must qualify for each.

An exact target still contains names. To approve only a present namespace and API, require
a signed condition binding C to an immutable reference for the cluster, namespace UID and
API assignment together. For example, the trusted API owner can attest
`(C, apis.example/boundTo, binding-9)`. Require that fixed reference for the current-only
rule. Only an explicitly approved family may requalify replacements without that pin. The
approval issuer, writer and guard must reject a bare reusable name as proof of this
binding. A fresh generated pair name alone cannot stop an old approval from minting new
access.

A grant must explicitly cover **the whole power** of the generated rule, including
readable fields, alternate served versions, changes via patch and any effects another
controller will perform. Require independent confirmation that the API assignment is safe
for the entire requested operation. Listing full objects can disclose status without
granting access to the separate status endpoint. Writes can return entire objects and
modify metadata, owner references and finalizers. A grant on the main endpoint may include
status changes when the
[status subresource](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/#status-subresource)
is disabled. The independent assignment verifier must approve the combined power of
existing rights and **all** concurrently grantable rights for this identity. Checking each
pair against the last committed set is insufficient if two safe-looking proposals can
combine into an unsafe one. If safety depends on which write wins, refuse native
projection. A declaration selecting a privileged identity or destination may convey those
powers indirectly.

- Only independently classified data APIs qualify. No automatic classification from a
  string prefix. Exclude control-plane APIs, RBAC, approval and evidence storage,
  credentials, workload execution, tokens, impersonation, proxies, arbitrary subresources,
  cluster-scoped resources and non-resource URLs. The bootstrap ceiling is independent of
  request and publisher metadata.
- If the intent requires filtering a list, narrowing by fields, proving ownership on each
  write, one-use approval, time-bounded access or immediate withdrawal, do not emit a
  broader rule. Leave the effect with an owner that can enforce those conditions without
  alternate direct access. For possible irreversible loss, require the independent action
  owner to prove recoverability or enforce exact one-use approval. Unknown recoverability
  cannot justify a write. If the entire power cannot be safely delegated, report
  `Blocked`.
- An approved family can grow as verifiers attest new endpoints and assignments. Protect
  the meaning of the assignment across schema changes, new served versions and API
  replacements before they become active. A new action with no faithful native mapping
  stays with its action owner. The package never blindly converts an action string to a
  permission.

## Compile one pair

Build a comparable descriptor from the exact capability, verified cluster and target
namespace identity, protected API assignment identity, principal, immutable release
reference and ServiceAccount namespace, name and UID. Use immutable identity references,
not resource versions or short-lived proof identifiers. A metadata refresh must not cause
reprovisioning.

Use one internal Go encoder on both sides. Encode a fixed-field struct with
`encoding/json.Marshal`, in declaration order, no maps or newline. Use these JSON keys in
order, all required strings except the nested capability and optional fields listed above.

```text
format (literal v1), capability {action, target {cluster, namespace, group,
resource, subresource?, name?}}, namespaceUID, apiAssignment, principal,
release, accountNamespace, accountName, accountUID
```

Omit absent keys, reject invalid UTF-8 and require exact re-encoding. Use opaque immutable
references supplied by protected owners. Use unpadded lowercase base32 of SHA-256 over
these exact bytes with the prefix `chomage-g-` for both object names. This is an indexing
convention. Always compare the full descriptor and object.

Use annotation `rbac.chomage.dev/descriptor` for the canonical bytes and label
`rbac.chomage.dev/managed` equal to `true`. No sensitive material belongs there. Ownership
requires a reserved name, independently protected creation and a complete descriptor
match. Do not rely on labels alone. Establish an empty or independently audited reserved
name space before enabling the webhook.

Use this non-secret fixture for the encoding test. The bytes are the single line without
its line terminator.

```json
{"format":"v1","capability":{"action":"resources.chomage.dev/v1/list","target":{"cluster":"primary","namespace":"data","group":"reports.example","resource":"reports"}},"namespaceUID":"ns-42","apiAssignment":"api-9","principal":"p-7","release":"release-a","accountNamespace":"inventory","accountName":"inventory-reader","accountUID":"sa-1"}
```

The two generated specs below include the expected names. Add the managed label and the
descriptor annotation above to each object.

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {namespace: data, name: chomage-g-a77vobr35qmzydpyy545m64ithdg5hjhiqwrjrv37wyc45iw74va}
rules:
  - apiGroups: ["reports.example"]
    resources: ["reports"]
    verbs: ["list"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {namespace: data, name: chomage-g-a77vobr35qmzydpyy545m64ithdg5hjhiqwrjrv37wyc45iw74va}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: chomage-g-a77vobr35qmzydpyy545m64ithdg5hjhiqwrjrv37wyc45iw74va
subjects:
  - kind: ServiceAccount
    namespace: inventory
    name: inventory-reader
```

Do not combine lists of resources and verbs. They grant their Cartesian product. Set
`resourceNames` only for an allowed single-name request. ServiceAccount subjects have an
empty API group. Never use a group, user or ClusterRole reference. The controller treats
both specs as immutable and never patches a pair.

Different justifications for the same descriptor share one pair. Replacing the identity,
release, capability or API assignment gives a new pair. Store neither expiry nor a
particular authorization path in the pair. The reconciler must recalculate those each
pass.

## Bootstrap the boundary

The namespace where a Role lives determines where the new permission applies. The
ServiceAccount can live in another namespace. Select the destination namespaces
explicitly. Keep the writer, webhook, control credentials, evidence stores and serving
dependencies outside them. A name match alone never authorizes reuse of a replacement
namespace.

A trusted bootstrap authority reconciles the following prerequisites. Each must be
verifiable again after interruption. Do not give the running writer the installer’s
credentials.

1. Establish the initial approval trust, independent publisher identities and protected
   evidence reads. Prove that the claimant cannot write the facts used to approve it or
   choose its own privileged identity. An environment that gives all subprocesses one
   privileged kubeconfig cannot supply this isolation.
2. Exclude competing writers, drain earlier writes, reserve the managed names and audit
   all existing Roles, RoleBindings, references and workload identities. An unknown
   existing object in the reserved set is a conflict. Do not adopt it. Prevent account
   name reuse, unauthorized workload creation, token issuance and impersonation as
   protected identities.
3. Deploy the independent webhook and its protected TLS trust. Verify readiness, request
   matching and denial on every API-server path in scope, including newly added servers.
   Use a harmless dry-run of a reserved object as a foreign identity with ordinary
   creation permission and verify the specific admission rejection. An unrelated
   authorization failure proves nothing. A successful configuration write, a healthy
   endpoint and an informer’s initial sync flag are each insufficient. Verify the expected
   admission response on each serving path. Under verified protection, repeat the complete
   audit before allowing any writer. After interruption restart these checks.
4. Only then enable namespace-local writer delegation. Before exposing the writer’s
   identity to its process, verify that a writer dry-run requesting unrelated rights is
   denied by the webhook. Verify denial during a simulated matching webhook outage in an
   authorized test environment. Keep the privileges disabled where enforcement is
   unsupported or unproven. These negative probes suffice for the initial gate.
5. Release the protected writer credential. Check a positive Role on the first eligible
   request, **after** enabling the writer. Test the positive binding and altered subject
   only against an actual verified Role. A
   [dry-run Role](https://kubernetes.io/docs/reference/using-api/api-concepts/#dry-run)
   does not persist.

In a target namespace such as `data`, use this **bootstrap** Role for the writer’s RBAC
mutations. Bind it only to the independently installed writer in the control namespace.
Reserve the bootstrap Role and binding name `access-writer` separately from the generated
prefix.

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {namespace: data, name: access-writer}
rules:
  - apiGroups: ["rbac.authorization.k8s.io"]
    resources: ["roles", "rolebindings"]
    verbs: ["get", "list", "create", "delete"]
  - apiGroups: ["rbac.authorization.k8s.io"]
    resources: ["roles"]
    verbs: ["escalate", "bind"]
```

This is **unsafe in isolation**. Kubernetes can permit role creation from existing held
rights, or explicitly via `escalate`. Binding has a separate containment or `bind` check.
A name allowlist cannot constrain a general top-level POST. A fixed list of existing Roles
would handle future recipients of those exact rights, but would leave new API groups
outside the delegation. Giving the writer unrestricted read access just to let it delegate
would expose all of that data to the writer. This design chooses namespace-local
delegation for verified future APIs and makes independent admission mandatory. It does not
delegate ClusterRole or ClusterRoleBinding writes. Both the writer’s own permissions and
the data permissions it can propose would otherwise be available for it to redistribute.

| Identity | Additional authority | Never give it |
|---|---|---|
| Writer | Read assigned non-secret evidence, current approvals and target identities | Update, patch or bulk delete of RBAC, direct projected data access, authority over its own controls |
| Webhook | Read the same evidence, Roles and RoleBindings in the selected namespaces, inspect identity and API assignments | RBAC writes, signer access, mutation of approvals or input facts |
| Both | Only the minimum reads needed to verify exact assignments, namespace and account identities | Access to each other’s tokens, certificate provisioning, workload mutation, impersonation, privileged pods, admission configuration or policy administration |

Use named reads for fixed identities and protected read-only assignment observations where
broad API discovery would expose unrelated data. Never request a recipient’s token.
Prevent the writer from changing guard traffic routing, trust bundles, images,
ServiceAccount assignment or any workload that can do so. Treat an actor with those powers
as part of the trust boundary. Protect non-grantable verifier and control identities even
if a forged request appears to qualify.

## Admission contract

Use one independently deployed **validating** webhook. Run the same decision logic on
fresh inputs. A native validating policy can constrain object shape, but it does not fetch
arbitrary live evidence or execute the Go checker. Do not substitute validation against a
writer-maintained allowlist.

The following is the matching portion of a webhook entry, excluding its protected
`clientConfig`. Generate the literal namespace list from the independently approved target
set. Require support for these fields. Never select by mutable object labels.

```yaml
name: guard.rbac.chomage.dev
admissionReviewVersions: ["v1"]
sideEffects: None
failurePolicy: Fail
matchPolicy: Equivalent
timeoutSeconds: 5
rules:
  - operations: ["CREATE", "UPDATE", "DELETE"]
    apiGroups: ["rbac.authorization.k8s.io"]
    apiVersions: ["v1"]
    resources: ["roles", "rolebindings"]
    scope: Namespaced
matchConditions:
  - name: protected-targets
    expression: 'request.namespace in ["data"]'
```

The API server calls the webhook on **all** matching mutations in the selected namespaces.
`Fail` covers an unavailable matching endpoint. A deleted, disabled or bypassed
configuration provides no protection. This trades availability for a smaller and
independently testable security boundary. An outage may block unrelated RBAC maintenance
there. Admission never intercepts ordinary reads. Other API operations and the webhook’s
own deployment path must not depend on these writes.

The setup authority must separately prevent other namespaced objects using these managed
pairs as garbage collection parents. The RBAC webhook cannot inspect updates to unrelated
resource kinds. Require this invariant from the destination’s admission boundary before
delegation and keep it through retirement. For example, an independently managed
[validating policy](https://kubernetes.io/docs/reference/access-authn-authz/validating-admission-policy/)
can reject protected Role or RoleBinding owner references on all affected namespaced
objects. Audit existing dependents before activation. If coverage cannot be proved, do not
enable projection in that namespace.

### Handler

Use a bounded HTTPS handler for `AdmissionReview` v1.
[Authenticate API servers](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/#authenticate-apiservers)
using separately pinned client trust. A serving certificate alone does not authenticate
incoming reviews. Require mutual TLS with a distinct client identity for the API servers.
Configure this through the control plane’s ValidatingAdmissionWebhook client credentials
and verify the service DNS name against the pinned serving CA. The webhook configuration’s
CA bundle alone covers only the server side. Where the required control-plane
configuration is unavailable, do not enable this writer. Decode the request, verify its
kind, resource, namespace, operation and authenticated request identity, then inspect the
final object after mutation. No side effects. Return the matching review version and
request UID, `allowed` and a sanitized reason. Malformed reviews, unreadable required
inputs, conflicts, timeouts and uncertain decisions cannot authorize changes. Set client
deadlines shorter than the webhook’s admission timeout. Treat dry-runs exactly like
writes.

Check the authenticated ServiceAccount username and UID. Deny a writer name with a missing
or different UID. Admission sees the effective identity, so trusted setup must prevent
[impersonation](https://kubernetes.io/docs/reference/access-authn-authz/user-impersonation/)
and minting equivalent tokens independently. Validate both old and new names, references
and namespace. Apply the following rules in order. Setup identity and expected delegation
come from the independent bootstrap configuration. Do not fetch them from objects
controlled by the writer.

| Request | Required outcome |
|---|---|
| Bootstrap Role, binding or any reference to the bootstrap Role | Only pinned setup may create the exact approved delegation or conditionally retire it. Deny all other references and changes |
| Pinned setup performing recovery of generated objects | Delete only under the same ownership, withdrawal and conditional checks as the writer |
| Non-writer touching any reserved object or referencing a reserved Role | Deny, including a foreign binding that would become effective later |
| Non-writer touching unrelated objects | No additional restriction from this webhook. Native authorization still applies |
| Writer touching an unreserved object or an unapproved target | Deny, including its own bootstrap delegation |
| Update or patch of managed Role or RoleBinding | Deny even when only metadata changes |
| Writer creates a managed object | Independently reconstruct and compare as described below |
| Writer deletes a managed object | Validate the old object, current withdrawal and conditional deletion |

For any ambiguous mutation of protected data, reject. No collection deletions. The
selected namespace must not grant an untrusted caller collection deletion over protected
types. Control-plane cleanup and namespace retirement require verified withdrawal and an
independent path, never a generic exemption for controllers or administrators.

### Create

- Require exact name, namespace and approved writer. Parse the descriptor only as an
  untrusted lookup key. Reject duplicate or unknown fields, wrong format, inconsistent
  target identity, conflicting ownership and a name that fails full recomputation.
- Obtain current evidence independently. Resolve the real subject, request and endpoint.
  Re-run the ceiling checks and `Check`. Rebuild both objects from trusted inputs. Compare
  typed, defaulted fields. No extra rules, subjects, references, annotations, finalizers,
  owner references or `generateName`. Ignore only server-assigned bookkeeping such as
  resource version, timestamps, managed fields and generated UID.
- For a Role, verify there is no incompatible binding that could become active. Never
  create a Role under a dangling foreign reference. For a RoleBinding, fetch the exact
  current Role, require its full descriptor and single rule to match and verify the
  account still belongs to the intended principal. Both Role and binding must be in the
  approved namespace. Reject a deleting dependency.
- Keep the writer’s own retry logic outside the webhook. A missing dependency makes
  admission fail. The next reconciliation can observe why.

### Delete

Read `oldObject` and the
[delete options](https://kubernetes.io/docs/reference/kubernetes-api/definitions/delete-options-v1-meta/).
Require the exact managed object and matching UID and resourceVersion preconditions. Use
explicit `Background` propagation. Reject orphan, foreground, unsafe or unrecognized
deletion options. Never use a managed pair as a garbage collection parent. Protect against
unintended cascading effects before delegating deletion.

Recompute authorization for **all** justifications of that descriptor. A removed request,
positively revoked rule or verified end of an assignment can prove loss of eligibility. A
verified loss of a mandatory prerequisite eliminates every path that needs it, even if the
package or API is gone. Resolve the old scope from its protected descriptor and retained
withdrawal evidence. Never require a new deployment or an old live account to retire
access. Stale data, an initial empty cache or an incomplete list prove nothing. Verify the
writer’s separate authority to retire that owned object.

Deleting a Role requires a most-recent complete read proving no RoleBinding still refers
to it. Do not silently release a reserved name for another owner. A conflicting object,
malformed old descriptor or impossible ownership claim blocks mutation and requires
independent recovery.

## Reconciliation algorithm

Use fresh, authenticated reads. Use Kubernetes most-recent reads (resourceVersion unset),
finish all pages of an inventory at one consistent revision and restart an expired
continuation. Never infer absence from a watch disconnect. Different collections are not
one transaction. Revalidate every external prerequisite immediately before each change.

1. Observe all requests and all existing managed pairs, including objects with no
   remaining source. Build the union of desired and observed descriptors. Index **all**
   RoleBindings in the target namespace by role reference to detect outside references.
   Examine both objects of every pair independently.
2. Derive a decision per request. A complete valid path suffices when all mandatory
   protections pass. A denied request remains `Blocked` even if it never produced an
   object. Missing required evidence yields `Unknown`. An independent proof can still
   support the same pair. A positive withdrawal must cover every path supporting that
   effect.
3. Derive at most one dependent mutation per pair per pass. Batch independent reads and
   proceed with unrelated pairs. Verify release handoffs in the old scope before enabling
   a conflicting replacement. Deterministic ordering is for diagnostics only.
4. Conditional creation uses a fixed name and create-only semantics. Deletion uses both
   UID and resourceVersion. Re-read on AlreadyExists, NotFound, conflict, failed
   admission, timeout or lost response. An identical existing object is success only after
   ownership and all prerequisites are checked. Never replace a foreign object.
5. A changed condition or immediate work yields `Pending` for the whole round. No polling
   inside `Reconcile`. Preserve independent reasons and use the normal Base ordering.
   Cancellation and execution failures are errors. No writes on verified agreement.

| Evidence and observation | Action |
|---|---|
| Allowed, neither object present | Create only the Role after checking references |
| Allowed, exact Role present alone | Recheck the assignment and create the binding |
| Allowed, only a binding exists | Rebuild a Role only after validating the exact binding, all references, live assignments and all grant conditions. Otherwise stop |
| Allowed, exact pair verified | No write |
| Proven withdrawal, binding present | Delete only the binding and verify absence on a new pass |
| Proven withdrawal, Role only | Delete the owned Role after verifying there are no references |
| Unknown intent, identity or authority | Preserve existing objects. Neither provision nor infer withdrawal |
| Mismatched object, unapproved reference or name reuse | Block the affected change. Isolate exposure through the independent security authority |
| Target already deleting | Block additions. Continue verified cleanup in terminating namespaces. Observe pending deletions on the next relevant event |

A lost reply, retry after a writer restart and an independent retained binding must all
converge without replaying a command log. Polling, timers and watches only arrange new
rounds. Recheck on approval changes, request changes, expiry, role drift, account and
release changes, API reassignment, guard health and recovery.

### Withdrawal and limits

Keep the cleanup identity, webhook and withdrawal evidence available until all owned
bindings and Roles have been observed absent. An independently authorized emergency
process can fence a recipient while ordinary evidence is unavailable. Before disabling
protection, disable the writer, deny it new tokens, remove all paths to its authority,
drain in-flight writes and verify final inventory. If this cannot be established, leave
protection enabled.

When a webhook fails, isolate the writer through the independent control namespace and
restore the guard first. The separate setup credential has standing authority to stop the
writer, deny it new credentials and conditionally withdraw its exact bootstrap binding
even when package evidence has been lost. The guard checks the protected setup identity,
approved bootstrap objects and their original versions before that retirement. This
exception does not authorize removal of generated objects without withdrawal proof. On
loss of coverage, treat access as unverified, fence the writer externally and audit all
affected rights before redelegating.

Before replacing a served API, the API owner publishes a verified end of the old
assignment. Both writer and webhook treat this as withdrawal for every pair requiring that
assignment. Stop new grants for that assignment, prevent old identities from issuing
requests, drain previously admitted writes, then inventory and verify cleanup again. The
API owner keeps reassignment blocked if any of these checks are unknown. Treat namespace
recreation the same way. An identifier change on an observation cannot revoke a native
right.

The webhook sees a proposal before commit. Revocation can race an already admitted write.
Admission plus repeated reconciliation does not make concurrent writes across systems
atomic. A delayed binding can appear after a cleanup read. Observe and remove it again.
Keep protected names and identity assignments isolated, including across restart or
namespace replacement. Immutable distinct names matter even when the final state is
correct. If two authorization caches refresh in different orders, a reused Role name could
combine a new set of rights with a previous recipient.

Before serving a restored inventory, keep the affected workload identities isolated from
the API. Restored native grants can be effective immediately. Permit independent recovery
owners to verify or withdraw surviving rights under the
[current authority](authorization.md#rotation-and-recovery). Release each subject only
after its complete assignment and effective rights are safe. Restarting admission alone
does not revalidate existing objects.

Report separately what each observation establishes.

- **Pair present or absent** from fresh reads of the two owned objects.
- **Authorization for one request** from a trusted independent
  [access review](https://kubernetes.io/docs/reference/access-authn-authz/authorization/#checking-api-access)
  with the actual identity, UID, groups, extras and exact attributes. This neither
  exercises admission nor proves the operation succeeded. Do not attribute a positive
  result to one particular binding.
- **No other path** requires independent proof across authorizers and identity controls.
  Do not infer this from deletion of a pair.

No review grants access. No clock removes a native RoleBinding. A stalled controller or
compromised writer can withhold cleanup indefinitely. A webhook outage can block
legitimate removals. Existing watches and already accepted operations can continue. If
that risk is outside the approval, refuse native projection. Never fall back to broader
RBAC.

## Acceptance checks

Use deterministic fixtures, an in-memory client and upstream Kubernetes API types. A fake
client does not enforce RBAC or call admission. Test pure decisions, native rule matching
and the AdmissionReview handler independently. The final integration scenarios require a
separately authorized real-cluster exercise, not a side effect of unit tests.

| Fixture | Required result |
|---|---|
| Verified new API from an approved source | Exact pair after two ordered changes and re-observation. Next pass makes no writes |
| Another publisher or a different API in the same Registry | No cross-assignment, even with separate valid origin proofs |
| First registration interrupted, earlier foreign definition or competing allocations | Resume only a verified reservation. No first-writer ownership or silent adoption |
| Replacement namespace or API after complete cleanup | An old fixed approval cannot produce a new pair. An approved family can qualify a replacement through fresh checks |
| Only package provenance or a copied Grant | No access |
| Recipient request asks for list only | No get, watch, separate status endpoint, second resource, cluster-wide list or access in another namespace |
| Two verbs requested for different resources | Separate pairs with no accidental cross product |
| Two proofs for the same right, one withdrawn | No mutation while another complete proof remains |
| Stale approval, wrong subject, stale API assignment or incomplete inventory | No new right and no cleanup from uncertainty |
| Withdrawal, interrupted after either delete | Fresh run discovers the remaining object, verifies and finishes |
| Forged managed label, extra subject, writer as recipient, extra rule, wildcard, foreign binding, changed protected metadata or ClusterRole reference | Admission denies every proposal |
| Delete without current withdrawal or preconditions | Admission denies. An independent authorized cleanup succeeds with proof |
| Recreated account with the same name or replaced API | Reuse fence prevents takeover. Never rely on a UID encoded in the Role name |
| Unreachable configured webhook, untrusted TLS or missing required evidence | No new matching grant. Existing rights can remain |
| Missing or bypassed webhook configuration | Never delegate. If already active, isolate and recover independently |
| Authorization withdrawn between admission and persistence | A later pass discovers and removes the delayed object |
| Grant for only owned rows, or only one API version | Refuse direct list permission |
| Guard activation and replacement | A binding created during setup is caught by the final audit. A disabled or stale guard cannot justify releasing the writer credential |
| Withdraw while an authorized watch is open | Check new requests and the existing stream separately. When termination matters, verify the old stream has closed or isolate the recipient |
| Split cache refresh | Present the old binding and new Role, then the reverse. New name pairs must never produce a cross-release grant |
| Destructive side effects | A binding allowing a write with uncontrolled deletion or owner references is refused |
| Clean restart without local state | Reconstruct the same descriptors and outcomes without incidental host files |

In a controlled integration test verify exact matching through the API server, including
updates via patch, deletion, equivalent versions, timeout, competing writers, namespace
retirement and recovery of the guard independently of the managed Roles. Check that the
writer cannot exercise the payload permission, mutate the guard, create cluster-wide RBAC,
impersonate the ServiceAccount or issue its tokens. Verify an actual scoped call by the
intended subject and a denial for a different subject. Always distinguish policy tests
from live enforcement.

## Upstream contracts

-
  [RBAC and escalation checks](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#privilege-escalation-prevention-and-bootstrapping)
  and
  [role reference semantics](https://kubernetes.io/docs/reference/kubernetes-api/rbac/role-binding-v1/)
  govern what the API server can represent.
-
  [RBAC privilege considerations](https://kubernetes.io/docs/concepts/security/rbac-good-practices/)
  cover indirect effects such as workload and token creation.
-
  [Webhook matching, reviews and failure behavior](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/)
  and
  [admission dependencies](https://kubernetes.io/docs/concepts/cluster-administration/admission-webhooks-good-practices/)
  define the separate validation boundary.
-
  [Read consistency](https://kubernetes.io/docs/reference/using-api/api-concepts/#resource-versions)
  and
  [delete preconditions](https://kubernetes.io/docs/reference/kubernetes-api/definitions/preconditions-v1-meta/)
  govern observation and conditional removal.
