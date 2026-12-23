# HTTPMessage

An HTTPMessage serves one public message and optional translations through the [HTTP Application](../README.md#serving-httpmessages). Enable `serveMessages` on the isolated release.

## Example

```yaml
apiVersion: http.example.org/v1alpha1
kind: HTTPMessage
metadata:
  name: hello
spec:
  message: Hello!
  translations:
    fr: Bonjour !
```

## [Spec](../../chart/crds/httpmessages.yaml)

| Field | Type | Description |
| --- | --- | --- |
| `message` | string | Required text, 1 to 200 characters |
| `translations` | map of strings | Up to 16 translations, each 1 to 200 characters |
| `enabled` | boolean | Serve the message and its translations. Defaults to `true` |

## Checking the result

For this example, check `/messages/hello.txt` for `Hello!` and `/messages/hello/fr.txt` for `Bonjour !`. Anyone who can reach the Service can read these responses.

With `serveMessages` enabled, a non-root Node.js process reads HTTPMessages every 15 seconds using a projected ServiceAccount token. It serves `spec.message` at `/messages/<name>.txt` and each entry in `spec.translations` at `/messages/<name>/<language>.txt`. Set `spec.enabled: false` or remove the declaration to withdraw the endpoints.

The chart’s own `/message.txt` stays available while the controller waits for access. Message endpoints return HTTP 503 until the first complete list. A temporary read failure leaves the last complete list in use. If Kubernetes denies access with HTTP 401 or 403, the controller stops serving those messages.
