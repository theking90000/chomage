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
- `public/images/` contains the hero, shared model sheets and network art. The topology overlay in `src/sections/network/Traffic.tsx` uses coordinates in the 1280 × 1024 diorama. When changing the angle, realign the firewall shield and the keyframes in `network.css` together. The packet sheet has 21 frames per row.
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

Build from a full checkout. The website reads Markdown from the parent repository at build time. Include changes to `docs/**`, `infrastructure/bootstrap/scaffold/README.md` and `infrastructure/bootstrap/installation/README.md` in the host's build triggers alongside `website/**`.

Edit the original Markdown and use relative links as on GitHub. Start each page with a single H1. The navigation in `src/lib/docs.ts` discovers resource pages automatically. Add other guides to the relevant section there. Fumadocs Core generates heading targets, the table of contents, highlighted examples and a static search index. Restart the dev server after editing Markdown outside the website.

Serve `out/` with clean HTML URLs. On Cloudflare Pages, `public/_redirects` maps `/v1` to the resource index and `/v1/machine` to the Machine page. Other hosts need equivalent HTTP redirects. To check the rules locally, run `npx wrangler pages dev out` after building. The Next.js dev server does not process this file.
