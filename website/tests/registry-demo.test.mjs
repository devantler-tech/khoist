import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { parseAllDocuments } from "yaml";

const demoUrl = "https://khoist.devantler.tech/start/registry-demo/";
const read = (path) => readFile(new URL(path, import.meta.url), "utf8");

test("the README link reaches the example product journey and the local quickstart", async () => {
  const [readme, html, composition] = await Promise.all([
    read("../../README.md"),
    read("../dist/start/registry-demo/index.html"),
    read("../../docs/examples/composition.yaml"),
  ]);
  assert.match(
    readme,
    new RegExp(`<a href="${RegExp.escape(demoUrl)}">\\s*<picture>`),
  );

  const products = parseAllDocuments(composition).map((document) => document.toJS());
  assert.equal(products.length, 3);
  assert.match(html, /<nav[^>]*aria-label="Sample products"/);
  for (const { metadata, spec } of products) {
    const section = html.match(
      new RegExp(
        `<section[^>]*aria-labelledby="${RegExp.escape(metadata.name)}"[^>]*>([\\s\\S]*?)</section>`,
      ),
    )?.[1];
    assert.ok(section, `missing product section for ${metadata.name}`);
    assert.ok(
      section.includes(`id="${metadata.name}" tabindex="-1"`),
      `missing keyboard focus target for ${metadata.name}`,
    );
    assert.ok(
      html.includes(`href="#${metadata.name}"`),
      `missing link to ${metadata.name}`,
    );
    assert.ok(section.includes(spec.name), `missing name for ${metadata.name}`);
    assert.ok(section.includes(spec.owner.name), `missing owner for ${metadata.name}`);
    for (const { productRef } of spec.inputs ?? []) {
      assert.ok(
        section.includes(`href="#${productRef.name}"`),
        `missing dependency link to ${productRef.name}`,
      );
    }
    assert.match(section, /<details[^>]*>\s*<summary[^>]*>Example API description/);
    for (const output of spec.outputs) {
      assert.ok(section.includes(output.protocol), `missing protocol for ${metadata.name}`);
      assert.ok(
        section.includes(new URL(output.url).pathname),
        `missing example path for ${metadata.name}`,
      );
    }
  }
  assert.doesNotMatch(html, /href="https:\/\/[^/]*\.example\.com[\/\"]/);
  assert.ok(html.includes('href="/start/quickstart/"'));
});
