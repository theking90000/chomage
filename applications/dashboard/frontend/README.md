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
- **Flux applied** shows the last reported applied revision. Compare it with the current `main` revision. The reconciliation view also shows which revision Flux has fetched.
- **Application status** counts the current conditions for applications matching Git. Select an application to see its reason and next action. Missing, stale or unreadable observations appear as unknown.
- The dashboard does not run a bootstrap plan. Machine timestamps are independent of Application and Flux timestamps.

The frontend requests `GET api/state` every 30 seconds while visible and when the page becomes visible again. A failed refresh preserves the last snapshot with a warning and its retrieval time. Observation times come from the API.

## Edit an Application

Open **Configuration** or follow a resource link. Each YAML view represents one public resource in the `chomage.dev` API group. Its display path identifies its kind and name. The editor selects the actual Git location. Keys and protected Application specifications stay out of the browser.

Choose **New application** to start from an approved template. Supply a distinct name and an optional authorized namespace. Leave the field blank for the default group. New trust boundaries require bootstrap.

1. Edit public values. Drafts stay in page memory.
2. Select **Validate** or press Ctrl+S or Command+S. The backend requests an editor preview against the loaded revision.
3. Select **Review changes** and inspect the resource diff. **Commit and push** publishes the reviewed change through the editor. Only the editor handles Git and its commit message.

The [API client](src/api.ts) sends the resource display key, content and revision with a same-origin CSRF header. The dashboard backend retains the editor approval. If another preview or a revision change invalidates your draft, refresh and validate again. Copy drafts before reloading the browser.
