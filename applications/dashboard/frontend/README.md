# Dashboard frontend

The dashboard is a React and TypeScript application. Vite produces static assets in `dist/`. The deployed server serves those assets and the API from the same origin. Node.js is only needed for development, tests and builds.

## Build and verify

Use a Node.js version matching `package.json`, such as 22.22.2 or 24.15.0. From this directory, run the following commands.

```sh
export npm_config_cache="$PWD/../../../.cache/npm"
npm ci --ignore-scripts
npm test
npm run build
```

The build includes strict type checking. Once the npm cache contains the packages for your platform, `npm ci --offline --ignore-scripts` can restore the same dependencies without network access.

The tests use synthetic API responses. The Vite development server only serves the frontend. To exercise the complete dashboard, serve the contents of `dist/` through the dashboard backend. Use a URL ending in a slash so both assets and relative API calls resolve under the same prefix.

## Read the overview

- **Git desired** shows the instance revision and its declared inventory.
- **Flux applied** shows the last reported applied revision. The comparison uses the target reported by the Flux source. When the target is missing, the current `main` revision is the fallback.
- **Workload health** counts independent application observations. A ready Flux reconciler alone cannot establish that a workload is ready. Missing readiness or observation time yields an unknown state.
- The infrastructure plan lists blockers separately from proposed changes. Machine timestamps are independent of workload and Flux timestamps.

The frontend requests `GET api/state` every 30 seconds while visible and when the page becomes visible again. A failed refresh preserves the last snapshot with a warning and its retrieval time. Observation times come from the API.

## Edit one document

Open **Configuration** or follow a resource’s configuration link. The editor works on complete public YAML files at any permitted path. A file can contain multiple resources separated by `---`. Its resource list shows the names and kinds of the documents that share it. A stream containing a Keyring or unsupported fields stays outside the editor.

Choose **New application** to copy an existing approved application to a new path. Supply a distinct resource name and any unused relative YAML filename. Only applications with public, nonprivileged values are available as templates. New packages and package version changes require review directly in Git.

1. Edit the YAML. Keep sensitive values out of the document. The draft stays in page memory.
2. Select **Validate** or press Ctrl+S or Command+S. The browser sends the file and base revision to `POST api/validate`. Editing the draft invalidates its previous check.
3. Select **Review changes**, inspect the diff and plan, then enter a commit message. The final action identifies whether the backend will make a local commit or also push it. Only this action sends `POST api/commit`.

A changed Git revision, live Flux binding or Git credential blocks submission. When the repository and underlying document are unchanged, select **Update and keep draft** and validate again. If upstream edited the same document, copy the draft before loading the latest version and reconciling the two edits. Closing or reloading the browser can lose an uncommitted draft.

Flux can reconcile watched workload changes after a push. Use `bootstrap --plan` and `bootstrap` in the instance checkout for host operations.

## Integration

The API boundary is in [src/api.ts](src/api.ts). Both write endpoints receive a JSON object containing `revision`, `path`, `content` and `message`, plus the `X-Chomage-CSRF` header. The editor requires a revision, an edit grant and a token. The server owns authentication, authorization, file selection, secret exclusion, validation and optimistic concurrency. The frontend stores no credentials in browser storage.
