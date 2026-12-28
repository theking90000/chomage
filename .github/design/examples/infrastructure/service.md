# What makes a service reachable?

[Design](../../README.md) / [Infrastructure example](README.md) / Service access

A deployment can be healthy while clients see the wrong site. Choose the
observer before claiming the service works. An internal job, a member
of a private network and an external client may require different paths.

```text
  Client ---- lookup name ----> Selected resolver ----> Published records
     |
     | connect to a returned address
     v
  TLS endpoint ------ request for intended host ------> Route
                                                         |
                                                    Service endpoint
                                                         |
                                                      Workload
```

The operator chooses the intended audience. Establishing private management
access to a host gives no instruction to publish its applications. A
public application need not expose the machine's management API.

## Follow one request for notes

| Condition | Accountable owner | Observation |
|---|---|---|
| An instance can serve the request | Workload owner | The intended revision is ready and has the required dependencies. |
| A route selects the right service | Route owner | The intended host and path reach that service, including when other routes exist. |
| An endpoint can receive traffic | Infrastructure or service owner | The advertised address is currently assigned to the intended destination. |
| Name resolution directs the client there | [Record owner](names.md) | The provider serves the correct owned values and a client can resolve them. |
| The endpoint presents the expected identity | [Certificate and endpoint owners](certificates.md) | A new connection for that hostname verifies the intended identity. |
| The application works for its users | The service owner or authorized observer | An appropriate end-to-end operation succeeds from the intended audience. |

Different existing tools can own these conditions. A shared ingress controller
can serve several applications without acquiring permission to edit their
Git declarations or read all application secrets.

## Diagnose the smallest failing interaction

If a direct authenticated request to the intended edge works but a normal
client reaches the prior address, inspect publication and intermediate
observations before changing the release. If the certificate is valid but
the wrong application answers, inspect route selection. If requests
arrive but saving a note fails, inspect the application and its data.

Automated probes must have bounded consequences. A health check should
never invent customer data, expose a credential or demand broad production
write access. Use an isolated test tenant where write behavior must be
verified.

See [moving traffic](traffic.md) when multiple answers are intentionally
valid during a transition.
