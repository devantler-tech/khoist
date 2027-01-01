# KHoist documentation

The user documentation is an Astro/Starlight site intended for `khoist.devantler.tech`.
Pages live in `src/content/docs/`; downloadable examples live in `public/examples/`.

## Preview and validate

From the repository root, use Node.js 24 or newer and the Go version in [go.mod](../go.mod).

```bash
npm ci --prefix website
npm run build --prefix website
npm run preview --prefix website -- --host 127.0.0.1
```

Open the local address printed by the preview command. Check navigation, search,
keyboard focus, narrow screens and both themes after changing layout or content.
The build checks internal routes and fragments and generates the search index.

The dependency overrides retain patched build tooling while upstream dependencies
catch up. The selector-parser pin addresses
[GHSA-rj75-hqrm-r3gf](https://github.com/advisories/GHSA-rj75-hqrm-r3gf);
remove it when the upstream code-highlighting dependency selects a patched version.

Check the downloadable declaration with the product's real offline checker:

```bash
PUBLISHER_PREFLIGHT_ENABLED=true go run ./cmd/product-check \
  --file website/public/examples/harbour-product.yaml
```

Install [lychee](https://lychee.cli.rs/guides/getting-started/) to check links. After building, run

```bash
bash scripts/documentation-links.sh website/src/content/docs website/public/robots.txt
```

Its root is `website/dist`; canonical site URLs resolve against that generated
content, including the sitemap. Other domains retain normal network checks.
CI builds the site for pull requests. The documentation workflow publishes only
from `main`. GitHub Pages settings own the custom domain and HTTPS enforcement.

The repository settings owner is
[`devantler-tech/.github`](https://github.com/devantler-tech/.github/issues/614).
The Pages site uses the `workflow` build type and `khoist.devantler.tech` as its
custom domain. Creating a new Pages site requires a maintainer-approved
bootstrap. Verify the live settings and the owner's reconciliation separately
from content publication.

Configure the Pages custom domain before DNS. The DNS target is a DNS-only CNAME
from `khoist.devantler.tech` to `devantler-tech.github.io`. The
[platform ExternalDNS integration](https://github.com/devantler-tech/platform/issues/4939)
reconciles `deploy/documentation/` from this repository's signed manifest artifact
through a product-scoped tenant identity. The product owns the DNS declaration;
the platform owns the tenant registration and shared writer. Its admission
boundary must be deployed and
verified before CRD discovery is enabled on the existing writer. Keep the current
TXT ownership, zone filters and routed-service discovery. Do not create a second
DNS writer or change the shared Gateway's target for this static site.
After each publication, the documentation workflow checks the public homepage,
guides, editor schema and Harbour example. It verifies links to the quickstart
from the homepage and registry demo. It names the page and the reason when a check
fails. Run the same check with `bash scripts/verify-documentation.sh`. Before calling a
new site or domain live, also read the tutorial and try the search yourself.

## Keep the guides accurate

Give each page a user task or a specific reference purpose. Start tutorials with
prerequisites and end with an observable result and cleanup. Check commands against
the current CLI, chart and API; state when a feature is optional or a provider path
has only controlled evidence. Retained implementation identifiers remain explicit
until the corresponding migration has shipped. Link to detailed repository
contracts rather than copying them into a second reference.

## Share picture

`public/brand/khoist-card.jpg` (1280 × 640 pixels) is the picture that chat apps and social sites show
with a shared link. `astro.config.mjs` names it for every page. The GitHub repository uses the same
picture, so replace both together: the repository copy is under Settings, Social preview.
