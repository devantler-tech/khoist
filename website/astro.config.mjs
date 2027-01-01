import starlight from "@astrojs/starlight";
import { defineConfig } from "astro/config";
import starlightLinksValidator from "starlight-links-validator";

export default defineConfig({
  site: "https://khoist.devantler.tech",
  integrations: [
    starlight({
      title: "KHoist",
      description:
        "Publish, discover and compose data products on Kubernetes through standard APIs.",
      favicon: "/brand/khoist-mark.svg",
      components: {
        // Adds the privacy page and the question about visitor statistics to every page.
        Footer: "./src/components/Footer.astro",
      },
      logo: {
        src: "./src/assets/khoist-mark.svg",
        replacesTitle: false,
      },
      social: [
        {
          icon: "github",
          label: "GitHub",
          href: "https://github.com/devantler-tech/khoist",
        },
      ],
      editLink: {
        baseUrl:
          "https://github.com/devantler-tech/khoist/edit/main/website/",
      },
      head: [
        // The picture that chat apps and social sites show with a shared link.
        {
          tag: "meta",
          attrs: {
            property: "og:image",
            content: "https://khoist.devantler.tech/brand/khoist-card.jpg",
          },
        },
        { tag: "meta", attrs: { property: "og:image:width", content: "1280" } },
        { tag: "meta", attrs: { property: "og:image:height", content: "640" } },
        {
          tag: "meta",
          attrs: {
            property: "og:image:alt",
            content:
              "KHoist: describe, connect and find data products on Kubernetes. A harbour crane lifts three connected blocks.",
          },
        },
      ],
      // The heading font is part of the site, so a visit makes no request to a font service.
      customCss: [
        "@fontsource-variable/bricolage-grotesque/opsz.css",
        "./src/styles/custom.css",
      ],
      plugins: [starlightLinksValidator()],
      sidebar: [
        {
          label: "Start here",
          items: [
            { label: "Overview", link: "/" },
            { label: "Explore the registry", link: "/start/registry-demo/" },
            { label: "Try a data product", link: "/start/quickstart/" },
            { label: "Install the controller", link: "/start/installation/" },
          ],
        },
        {
          label: "Guides",
          items: [
            { label: "Publish an API", link: "/guides/publish-an-api/" },
            {
              label: "Check declarations",
              link: "/guides/check-declarations/",
            },
            { label: "Consume a product", link: "/guides/consume-a-product/" },
            { label: "Compose products", link: "/guides/compose-products/" },
            { label: "Export a dataspace catalog", link: "/guides/export-a-catalog/" },
            {
              label: "Use your AI assistant",
              link: "/guides/use-your-ai-assistant/",
            },
            { label: "Upgrade an installation", link: "/guides/upgrade/" },
          ],
        },
        {
          label: "Understand KHoist",
          items: [
            {
              label: "Architecture and ownership",
              link: "/concepts/architecture/",
            },
            {
              label: "Capabilities and maturity",
              link: "/concepts/capabilities/",
            },
          ],
        },
        {
          label: "Reference",
          items: [
            { label: "DataProduct", link: "/reference/dataproduct/" },
            { label: "Registry HTTP API", link: "/reference/registry-api/" },
            { label: "Configuration", link: "/reference/configuration/" },
            { label: "Troubleshooting", link: "/troubleshooting/" },
          ],
        },
      ],
      tableOfContents: { minHeadingLevel: 2, maxHeadingLevel: 3 },
      pagination: true,
    }),
  ],
});
