# Chomage website

The website publishes [the user guide](../docs/README.md) and the illustrated pages about Chomage. The examples on the site use local data. You can work on the site without a cluster.

## Edit documentation

Edit the Markdown in [docs](../docs/). Start each page with one level-one heading. Use relative links to Markdown files and headings so they work on GitHub and on the site.

[The navigation](src/lib/docs.ts) sets the reading order for the system, setup and application guides. When an application defines its own resources, put its guide in `docs/applications/<app>/README.md` and write one Markdown page per CRD beside it. Register the directory with `application("<app>")`, as for [Edge](../docs/applications/edge/README.md). Each application name opens its guide directly. The sidebar lists its CRD pages underneath.

Use the code fence info string `yaml package` for the optional Package example on application pages. The site places the example in a disclosure beside the CLI command. GitHub displays the complete YAML.

Place each core resource page in [docs/resources](../docs/resources/) under its exact API group, such as `networking.chomage.dev`. The directory name groups pages in the sidebar and appears in their URLs and search results. Link every resource page, including application resources, from the [API overview](../docs/resources/README.md). Links to other repository files open the current source on GitHub.

The same pages feed the sidebar, search and sitemap. If you move a page, update incoming links and [redirects](public/_redirects). Restart the development server after editing Markdown outside `website/`.

## Preview

Use Node.js 22.13 or newer and npm in this directory.

```sh
npm ci
npm run dev
```

Open [the documentation](http://localhost:3000/docs). The illustrated pages live in [src/app](src/app/) and use components from [src/sections](src/sections/).

## Verify and export

```sh
npm run check
npx playwright install chromium
npm test
npm run build
```

Playwright starts the development server on port 3100. Set `CHROMIUM_PATH` to use an installed browser or `PLAYWRIGHT_BASE_URL` to test an existing site.

Build from a checkout that includes `docs/` and the package schemas linked by the reference. The static export in `out/` expects clean URLs at the root of the host. Cloudflare Pages processes `_redirects`. The development server does not.
