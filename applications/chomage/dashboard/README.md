# Chomage dashboard

Explore a cluster, trace a request from DNS to a pod, and review changes to the configuration in Git. This standalone React frontend runs against a local example. It never authenticates, contacts a cluster or writes to a repository.

| Cluster overview                                                                           | Network topology                                                                |
| ------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------- |
| [![Cluster usage, applications and recent activity](docs/overview.jpg)](docs/overview.jpg) | [![Editable paths from DNS to workloads](docs/topology.jpg)](docs/topology.jpg) |

## Run locally

Use Node.js 22.13 or later in the 22 line, or Node.js 24+, and pnpm 9.2.0. From this directory run

```sh
pnpm install --frozen-lockfile
pnpm dev
```

Open the URL Vite prints. Press **Ctrl K** or **⌘ K** to search for a page, app, tab, node or hostname. Try these paths.

- Open `/network?trace=jellyfin`. Select a route, inspect its zone, change target nodes and see the expected addresses. On small screens switch between a single path and the full map.
- Change replicas under `/applications/jellyfin/settings`, then change scheduling on a node. **Review changes** shows one patch. Undo a field or discard a resource before submitting.
- Start at `/applications/add/nextcloud`. Add a second hostname under a different zone. Check the deployment plan, review the app and routes together and submit the example. **Refresh** reads the new desired revision. The application remains unobserved until a runtime observation exists.

| Command                                            | Purpose                                                      |
| -------------------------------------------------- | ------------------------------------------------------------ |
| `pnpm typecheck`, `pnpm lint`, `pnpm format:check` | Run individual strict TypeScript, ESLint and Prettier checks |
| `pnpm check`                                       | Run all three checks                                         |
| `pnpm format`                                      | Format frontend source, configuration and Markdown           |
| `pnpm build`                                       | Type-check and emit static files to `dist/`                  |
| `pnpm preview`                                     | Inspect a local build                                        |

Serve the contents of `dist/` at the origin root. For browser navigation to a client route such as `/nodes/freak1/network`, return `index.html` with a successful status while preserving the URL. Serve actual files normally and return a missing-file error for unknown asset URLs. A static host is sufficient.

## Explore data states

In development, open a URL with `?scenario=` on a fresh page load, for example `/applications/jellyfin/overview?scenario=unhealthy`. The selection initializes the tab. Reloading discards its drafts and simulated history. A static build always starts with the populated example.

| Scenario                                  | What to inspect                                                                                                |
| ----------------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| `default`, `empty`, `no-apps`             | Populated cluster, empty cluster, or machines without optional apps and providers                              |
| `loading`, `refresh`, `error`             | Delayed initial read, background refresh with existing data, or initial error with Retry                       |
| `stale`, `partial`, `unavailable`         | Aged data, missing Jellyfin probes and logs, or missing metrics                                                |
| `desired-only`, `actual-only`             | Declared Jellyfin without a deployment, or running Grafana without a declaration                               |
| `pending`, `failed`, `drift`, `unhealthy` | Jellyfin rollout in progress, reconciliation failure, version skew, or degraded probes with a ready deployment |
| `viewer`, `draft`, `submitted`            | Read-only access, changes across two resources, or acceptance awaiting a new observation                       |
| `conflict`, `rejected`, `unknown`         | Submit the prepared draft to see a changed revision, refusal, or ambiguous outcome with retry blocked          |

For a missing resource visit `/applications/missing`. For an empty search try `/applications?q=absent`.

## Where to make changes

- [src/app](src/app) owns React Router paths, the shell, search and workspace lifecycle. Add a page component inside its feature, register its route in `Pages.tsx` and add a destination in `navigation.ts` when it belongs in navigation and search. Keep identifiers, shareable filters and tabs in the URL. Load substantial independent pages lazily.
- [src/features](src/features) owns operations, resource workspaces, metrics, catalog setup, networking and review. For a feature, first identify the information its view needs. Add typed selectors beside the view, reuse existing resource projections and keep input state near the form. Use ordinary React components for application-specific views. Keep app names and optional capabilities out of the shell.
- [src/data](src/data) holds the frontend model and edit operations. `useData()` exposes the last snapshot and the proposed resources separately. Stage desired changes through the workspace and read runtime and probe data from the snapshot. Setup drafts survive route changes in memory. Persisted preferences are limited to the metrics range.
- [src/dev](src/dev) owns deterministic samples, scenario selection behavior and illustrative patch generation. Extend related fixtures together so the same IDs appear across views. `main.tsx` selects a session. The boundary in `src/data/source.ts` can change independently of presentation.
- [src/ui](src/ui) supplies accessible controls, panels, rows, status indicators and native modal dialogs. Use tokens from [src/styles](src/styles) for color, spacing, typography and layering. Prefer the shared controls, Lucide icons with accessible names on icon buttons, and feature-local CSS for specialized layouts.

The supplied artwork, Inter [font license](public/inter-license.txt) and Simple Icons marks are bundled locally. Brand marks come from the supplied Simple Icons collection via Iconify (CC0 1.0) and belong to their respective owners.

## Limits

Sign-in, alert acknowledgement, generated previews, history and submission outcomes are examples. File names, YAML, placement estimates and validation rules illustrate the UI and cannot be used to configure a real instance. The app does not fetch live logs, verify DNS or deploy changes. The example uses a single cluster snapshot and static sample windows. Real authorization, precise edit ownership, update timing, patch provenance and application-specific integrations remain open. See [Data requirements](DATA_REQUIREMENTS.md).
