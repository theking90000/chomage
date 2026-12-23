# Chomage website

This directory contains a standalone Next.js App Router project. Run the commands below from `website/` with Node.js 22.13 or newer and npm. The demos use local example data and require no cluster, GitHub token or backend.

## Local development

```sh
npm ci
npm run dev
```

Open [localhost:3000](http://localhost:3000). Next.js refreshes the page as you edit.

## Making changes

- `src/app/page.tsx` sets the section order. Each section owns its React components, copy and CSS under `src/sections/`. Keep styles local to the section.
- `src/app/globals.css` holds shared typography, colors and layout. Reusable UI is in `src/components/`.
- `src/hooks/useDemo.ts` starts scenes on entry and resets them on exit. Use `useDemo` for repeating animations or `useSequence` with a stable array of millisecond offsets for stepped demos. Keep a readable final state for people who pause motion.
- `public/images/` contains the hero, shared model sheets and network art. The network models and paths share a 1280 × 1024 viewBox in `src/sections/network/Traffic.tsx`. The two rented servers use their cable paths for motion. Keep the vertical home route in `network.css` aligned with the firewall. The packet sheet has 21 frames per row.
- `public/fonts/` contains local WOFF2 fonts and their licenses. The site makes no runtime font requests to third parties.

## Checks and static export

```sh
npm run check
npx playwright install chromium
npm test
npm run build
```

The check runs type generation, TypeScript, ESLint and Prettier. Use `npm run format` to apply formatting. Playwright starts a local dev server on port 3100. To reuse an installed Chromium binary, set `CHROMIUM_PATH` to its absolute path.

The production build writes a static site to `out/`. Serve that directory at the root of an HTTP origin. Set `PLAYWRIGHT_BASE_URL` to the URL of a running site to test an existing build.

## Documentation

Build from a full checkout. The website reads Markdown from the parent repository at build time. Include `docs/**` and `applications/*/docs/**` in the host’s build triggers alongside `website/**`.

Edit the original Markdown and use relative links as on GitHub. Start each page with a single H1. The navigation in `src/lib/docs.ts` discovers pages in the CLI, resources, applications and integrations directories automatically. Fumadocs Core generates heading targets, the table of contents, highlighted examples and a static search index. Restart the dev server after editing Markdown outside the website.

For an independent Application, add `applications/<name>/docs/README.md` to publish the overview at `/docs/applications/<name>`. Guides under `docs/` keep their relative path below that URL. Put resource references in `docs/resources/<slug>.md` to publish them at `/docs/resources/<name>/<slug>`. The build adds links to both indexes, uses the directory name for resource ownership and rejects duplicate routes. Keep proposals in `DESIGN.md` and contributor instructions in the Application’s top-level README, outside the published tree. See the [HTTP example](../applications/http/docs/README.md).

Serve `out/` with clean HTML URLs. On Cloudflare Pages, `public/_redirects` redirects the old component and resource URLs to the new pages. For example, `/v1/machine` and `/docs/resources/machine` both lead to `/docs/resources/core/machine`. Other hosts need equivalent HTTP redirects. To check the rules locally, run `npx wrangler pages dev out` after building. The Next.js dev server does not process this file.
