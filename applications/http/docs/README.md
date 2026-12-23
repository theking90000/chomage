# HTTP

The HTTP Application serves short text messages at URLs that other applications in your cluster can read.

Use the [welcome example](../examples/welcome.yaml) to check that a change in Git reaches a running service. Set `spec.values.message` to `Hello from Git`, then request the message from another application in the same namespace.

```sh
curl http://welcome/message.txt
```

```text
Hello from Git
```

Change the message in Git and repeat the request to see when the new text is available. Anyone who can reach the service can read it.

## Serving HTTPMessages

To give each message its own URL, choose these settings before installation. Set `spec.namespace` to `isolated` and `spec.values.serveMessages` to `true` on your [Application](../../../docs/resources/core/application.md#example). Then declare an [HTTPMessage](resources/http-message.md) for each message you want to share.

For example, a message named `hello` with a French translation gives you two URLs.

| Path | Response |
| --- | --- |
| `/messages/hello.txt` | `Hello!` |
| `/messages/hello/fr.txt` | `Bonjour !` |

Set `spec.enabled` to `false` on the message to take both URLs offline without deleting the text from Git.
