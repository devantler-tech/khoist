import assert from "node:assert/strict";
import { readFile, stat } from "node:fs/promises";
import test from "node:test";

const dist = new URL("../dist/", import.meta.url);
const canonicalRoute = /^https:\/\/khoist\.devantler\.tech\/(?:[a-z0-9-]+\/)*$/;

test("the built llms.txt links to canonical KHoist documentation pages", async () => {
  const index = await readFile(new URL("llms.txt", dist), "utf8");
  const links = Array.from(
    index.matchAll(/\[[^\]\r\n]+\]\(([^)\r\n]+)\)/g),
    ([, href]) => href,
  );
  assert.ok(
    links.some((href) => href.startsWith("https://khoist.devantler.tech/guides/")),
    "llms.txt must link to at least one KHoist guide",
  );

  for (const href of links) {
    assert.match(href, canonicalRoute, `noncanonical documentation URL: ${href}`);
    const { pathname } = new URL(href);
    const page = await stat(new URL(`.${pathname}index.html`, dist));
    assert.ok(page.isFile(), `missing built page for ${href}`);
  }
});

test("the built assistant guide links to the documentation index", async () => {
  const guide = await readFile(
    new URL("guides/use-your-ai-assistant/index.html", dist),
    "utf8",
  );
  assert.match(
    guide,
    /<a\b[^>]*\shref="\/llms\.txt"[^>]*>/,
    "the assistant guide must link to /llms.txt",
  );
});
