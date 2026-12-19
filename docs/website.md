# Website and installer

`website/` is the [9lives.run](https://9lives.run) landing page, a Next.js app
deployed by Vercel (project `9lives-run`, root directory `website`). Merging a
change under `website/` to `main` deploys it to production; pull requests get
preview deployments. Vercel checks the full diff from the last successful
deployment of the branch (`VERCEL_GIT_PREVIOUS_SHA`) to `HEAD`. It skips the
build when that diff leaves `website/`, `install/` and the documentation
inputs unchanged. A missing baseline triggers a build, so the first preview
includes website changes even when the last commit only edits the changelog.
So does a baseline the clone no longer has, as after a rebase, or any other
failure of the comparison.
See `ignoreCommand` in `website/vercel.json`.

The website is a separate npm project with its own lockfile outside the
repository’s npm workspaces.

`install/9l.run.sh` is the canonical installer. `website/public/install.sh`
must be a byte-identical copy: `curl -fsSL https://9lives.run/install.sh | sh`
serves it, and the site's proxy sends non-HTML requests for `/` to it. The
installer downloads one checksum-verified release, the one GitHub marks Latest
unless `NINELIVES_VERSION=vX.Y.Z` pins another, and installs `9l`,
`LICENSE`, `NOTICE` and `THIRD-PARTY-NOTICES.txt` by renaming them from a fresh
staging directory. It refuses a destination `9l` that is a symlink or another
CLI, and legal-file destinations that are not regular files.

## Documentation at docs.9lives.run

The documentation host serves the overview at `/` and articles at `/docs/<slug>`.
The Next.js proxy sends legacy `9lives.run/docs` URLs to those addresses with a 301.
It preserves the query string and leaves previews on their own host. The installer
redirect applies only to the main landing page and previews. The docs host serves
its own `/robots.txt` and `/sitemap.xml` from the static `docs-` files.
Submit both hosts’ sitemaps in the 9lives.run domain property in Search Console.

Run `npm ci` and `npm run dev` in `website/` from a full checkout. Local builds use the Markdown and SDK manifest from that checkout. When Vercel supplies just `website/`, the build fetches the catalog sources and SDK manifest from the public repository at `VERCEL_GIT_COMMIT_SHA`. A missing commit or source file stops the build. Enable files outside the root directory in Vercel to use the checkout directly.

`scripts/docs-catalog.mjs` defines the navigation, source paths and page descriptions. Add each new guide URL to `public/docs-sitemap.xml`. Keep the stable slug when changing a guide’s title. Add the source to the workflow paths and the Vercel ignore command if it sits outside the existing inputs.

The predev, pretest and both prebuild hooks run `node scripts/docs.mjs`. Rerun it after editing Markdown while the dev server is running. It builds the server-only page data, plain Markdown copies under `/docs-source/` and a local search index that loads when someone opens search. The compiler disables raw HTML, highlights fenced examples, checks internal heading links and sends repository links outside the catalog to GitHub. Include only public, reviewed examples. The transfer panel uses the validated records shared with `/transfer-demo`. It never starts a device.

## Checks

```sh
cd website && npm ci && npm run lint && npm test && npm run build && npm run build:vercel
python -m pytest -q install website/test_site.py   # needs pytest
node --test website/scripts/indexnow.check.mjs
```

The `Website` workflow runs the same checks for changes to `website/` or
`install/`. The installer tests use fixture releases and no network.

## Which release the installer installs

Without `NINELIVES_VERSION`, the installer follows the
`https://github.com/Quality-Max/9lives-runner/releases/latest` redirect and
accepts stable `vX.Y.Z` tags under the exact GitHub repository paths
`Quality-Max/9lives-runner` and `Quality-Max/9lives`. The latter is allowed as a
final URL for a [future rename](releases.md#repository-rename-checklist).
All lookups and asset requests start at the runner path. This avoids
the unauthenticated GitHub API rate limit. The release workflow
creates each release without marking it Latest, and its final `latest` job
marks it Latest only after the published archives, checksums and provenance
attestations were verified and the SDK was published, and only if it is the
highest stable version (see [Releasing](releases.md)). A release that fails
before then never reaches `curl -fsSL https://9lives.run/install.sh | sh`, and
no installer or website change is needed per release. The homepage only names the version used
for a recording. `NINELIVES_VERSION=vX.Y.Z` still installs a
specific release, and the downloaded binary must report that version.

Search-engine submission after deploys is described in [IndexNow](indexnow.md).

## llms.txt

`website/public/llms.txt` is the agent-facing index served at
`https://9lives.run/llms.txt`. Its examples are copied from this repository's
docs, demos and tests, and its documentation links point to raw Markdown on
`main`. Installation guidance stays versionless. `website/test_site.py`
fails when a linked repository file is missing, an example uses a `9l`
subcommand the CLI does not have, the MCP tool list drifts from
[the MCP guide](mcp.md), a version number appears, or the copied release-lab
specs change. Update the file when a command, tool or documented limit changes.
Campaign images are listed in [meme assets](marketing/meme-assets.md).

## Branding, demo, and GitHub overview

The homepage and offline overview use original QualityMax wordmarks, DM Sans /
Space Grotesk fonts, and Zinc/Indigo tokens from branding revision
`d295da3755e06c679445ebfd43cd88bfb6a4ec15`. Assets are local in `public/brand/`.
Both themes use the demo's `9lives-demo-theme` preference. With no saved choice,
they follow the OS theme; blocked storage still allows a choice for the page.

Edit the homepage, run a local preview, then export its framework-free GitHub
Pages version with `node scripts/export-overview.cjs` from the repository root.
See [the overview workflow](explainer/README.md). The [transfer example](../demo/transfer/README.md) describes the two local recordings.
The homepage serves WebM and MP4 with PNG posters from `website/public/transfer/`.
The exporter copies the assets for Pages. The README uses GIFs in `docs/assets/`.
Run `node scripts/site-smoke.cjs` against the preview to verify playback and
regenerate the social preview from `website/public/og.svg`.

`docs/explainer/demo.html` is canonical; run `node scripts/sync-demo.cjs` to
refresh the Vercel mirror without losing its consent-gated analytics. All five
chapter hashes (`locator`, `coverage`, `flow`, `live`, `proof`) are direct links.

Only `/demo.html` allows QualityMax (`https://qualitymax.io` and
`https://www.qualitymax.io`) to embed it, through a separate non-overlapping CSP
rule. Other pages retain `frame-ancestors 'none'`. The QualityMax landing page
loads the iframe only on request and keeps a full-page fallback link. Opening
or embedding the demo displays saved results; it never launches Codex or tests.

`node scripts/site-smoke.cjs` verifies theme behavior, responsive overflow,
loaded assets, chapter links, portable overview controls, and allowed/blocked
cross-origin embedding. `node scripts/demo-smoke.cjs` verifies the demo itself.

## Search and guide pages

Use the static routes under `website/app/(guides)` for links that must always
return HTML, including clients that send only `Accept: */*`. The root keeps
its installer contract. Maintain a guide's visible answer, metadata and source
links together. Add its URL to the footer, guide navigation, sitemap and
`llms.txt`. The GitHub Pages overview uses the main site's canonical URL.
Re-export it after changing the home page or shared footer.

The token counts on the two comparison pages come from
`website/app/(guides)/compare/tokens.ts`. Its test checks every number against
the recorded [token study](benchmarks/2026-12-18/token-study.json), so a new
study updates both files.

The Website workflow runs `scripts/search-smoke.cjs` through the usual
`node scripts/site-smoke.cjs` check. It fetches both sitemaps, visits every
listed page without JavaScript and checks titles, canonical URLs, social
images, structured data and guide links. A successful crawl establishes
availability only. Use Search Console and Bing Webmaster Tools to check
indexing after deployment.
