# Website

This website is built using [Docusaurus](https://docusaurus.io/), a modern static website generator.

## Installation

```bash
yarn
```

## Local Development

```bash
yarn start
```

This command starts a local development server and opens up a browser window. Most changes are reflected live without having to restart the server.

## Build

```bash
yarn build
```

This command generates static content into the `build` directory and can be served using any static contents hosting service.

## Deployment

GitHub Pages deployment is wired for a custom domain and a configurable GitHub org/repo.

Before deploying:

- set `DOCS_SITE_URL=https://<custom-domain>`
- set `DOCS_GITHUB_ORG=<github-org>`
- set `DOCS_GITHUB_REPO=<github-repo>`
- optionally set `DOCS_GITHUB_BRANCH=<default-branch>` (defaults to `main`)

`docs-deploy` derives `build/CNAME` from `DOCS_SITE_URL`, so the custom-domain host only needs to be set in one place.

Then run:

```bash
npm run build
npm run deploy
```

## Dependency Overrides

`package.json` forces `domutils` to 4.1.0, the first release that fixes its six published advisories. Do not go back to 3.x.

Known risk: `cheerio`, `cheerio-select`, `css-select` and `htmlparser2` in this tree declare older `domutils` versions. No release of `cheerio`, `cheerio-select` or `renderkid` accepts version 4 yet. Version 4 no longer exports `isTag`, so CSS selector calls in these packages throw `adapter.isTag is not a function`:

- **Blog feeds** (`@docusaurus/plugin-content-blog`, through `cheerio`): feed generation fails. The site sets `blog: false`, so the build does not use this code. Do not enable the blog plugin while this override is in place.
- **HTML template errors** (`html-webpack-plugin`, through `pretty-error` and `renderkid`): the formatter fails and the plugin shows the original error without formatting.

Remove the override when these packages accept `domutils` 4.
