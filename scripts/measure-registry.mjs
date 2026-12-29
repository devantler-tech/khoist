// Use the browser's own throttling and the real embedded workspace. Node 22+.
// Run from the repository root. See docs/controller-scale.md for the protocol.
import assert from "node:assert/strict";
import { spawn, execFileSync } from "node:child_process";
import { once } from "node:events";
import { existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { get } from "node:http";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { gunzipSync } from "node:zlib";

const [folder, mode = "measure"] = process.argv.slice(2);
if (!folder || !["measure", "check", "compare", "keyboard"].includes(mode))
  throw new Error("Usage: node scripts/measure-registry.mjs NEW_DIR [measure|compare|check|keyboard]");
const check = mode === "check";
const root = resolve(folder);
mkdirSync(root);
let out = root;
const before = process.env.KHOIST_REGISTRY_BASELINE;
if (mode === "compare") {
  assert.ok(before, "Set KHOIST_REGISTRY_BASELINE to the old test binary");
  for (const phase of ["before", "after"]) mkdirSync(join(root, phase));
}
const work = mkdtempSync(join(tmpdir(), "khoist-browser-"));
const binary = process.env.KHOIST_REGISTRY_BINARY || join(work, "registry.test");
const executable = process.env.CHROMIUM || "chromium";
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const round = value => Math.round(value * 10) / 10;
const save = (name, value) => writeFileSync(join(out, name), JSON.stringify(value, null, 2) + "\n");

function chromium() {
  const args = ["--headless", "--remote-debugging-pipe", "--no-first-run",
    "--disable-background-networking", "--disable-dev-shm-usage", "--disable-gpu",
    "--no-default-browser-check", "--user-data-dir=" + mkdtempSync(join(work, "profile-"))];
  const browser = spawn(executable, args, { stdio: ["ignore", "ignore", "pipe", "pipe", "pipe"] });
  const pending = new Map();
  for (const pipe of browser.stdio.slice(3)) pipe.on("error", err => {
    if (err.code !== "ECONNRESET" && err.code !== "EPIPE") throw err;
  });
  let errors = "", buffer = "", id = 0;
  browser.stderr.on("data", data => { errors = (errors + data).slice(-2000); });
  browser.on("exit", () => {
    for (const { reject } of pending.values()) reject(new Error("Chromium stopped " + errors));
  });
  browser.stdio[4].setEncoding("utf8").on("data", data => {
    const messages = (buffer + data).split("\0");
    buffer = messages.pop();
    for (const message of messages) {
      const reply = JSON.parse(message);
      const promise = pending.get(reply.id);
      if (!promise) continue;
      pending.delete(reply.id);
      if (reply.error) promise.reject(new Error(reply.error.message));
      else promise.resolve(reply.result);
    }
  });
  const send = (method, params = {}, sessionId) => new Promise((resolve, reject) => {
    pending.set(++id, { resolve, reject });
    browser.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + "\0");
  });
  return { send, browser };
}

async function newPage(send, dark) {
  const { browserContextId } = await send("Target.createBrowserContext");
  const { targetId } = await send("Target.createTarget", { url: "about:blank", browserContextId });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const call = (method, params) => send(method, params, sessionId);
  await call("Emulation.setDeviceMetricsOverride", {
    mobile: true, width: 390, height: 844, deviceScaleFactor: 2,
  });
  await call("Emulation.setTouchEmulationEnabled", { enabled: true });
  await call("Emulation.setEmulatedMedia", {
    features: [{ name: "prefers-color-scheme", value: dark ? "dark" : "light" }],
  });
  await call("Network.enable");
  await call("Network.setCacheDisabled", { cacheDisabled: true });
  if (!check) {
    await call("Emulation.setCPUThrottlingRate", { rate: 4 });
    await call("Network.emulateNetworkConditions", {
      offline: false, latency: 150, downloadThroughput: 200000, uploadThroughput: 93750,
      connectionType: "cellular3g",
    });
  }
  await call("Page.enable");
  await call("Page.addScriptToEvaluateOnNewDocument", { source: `
    window.cardAdds = window.peakCards = 0;
    new MutationObserver(records => {
      for (const record of records) for (const node of record.addedNodes)
        if (node.classList?.contains("product-card")) {
          window.cardAdds++;
          if (!window.firstCard) requestAnimationFrame(() => requestAnimationFrame(() => {
            window.firstCard ??= performance.now();
          }));
        }
      window.peakCards = Math.max(window.peakCards, document.querySelectorAll(".product-card").length);
    }).observe(document, {subtree:true, childList:true});
  ` });
  const evaluate = async expression => {
    const result = await call("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description);
    return result.result.value;
  };
  const wait = async expression => {
    for (let i = 0; i < 600; i++) {
      if (await evaluate(expression)) return;
      await sleep(30);
    }
    throw new Error("Page did not reach " + expression + " " + await evaluate("document.body.innerText.slice(0,600)"));
  };
  return { browserContextId, call, evaluate, wait, close: () => send("Target.disposeBrowserContext", { browserContextId }) };
}

async function api(url, route) {
  const start = performance.now();
  const response = await new Promise((resolve, reject) =>
    get(url + route, { headers: { "Accept-Encoding": "gzip" } }, resolve).on("error", reject));
  const chunks = [];
  for await (const chunk of response) chunks.push(chunk);
  const bytes = Buffer.concat(chunks);
  const raw = response.headers["content-encoding"] === "gzip" ? gunzipSync(bytes) : bytes;
  const stats = { path: route.split("&continue")[0], status: response.statusCode,
    ms: round(performance.now() - start), wire: bytes.length, decoded: raw.length };
  return { stats, body: JSON.parse(raw) };
}

async function apiTrial(url, n) {
  const pages = [];
  const start = performance.now();
  let cursor = "", count = 0;
  do {
    const { stats, body } = await api(url, "/api/v2/products?limit=100" +
      (cursor ? "&continue=" + encodeURIComponent(cursor) : ""));
    assert.equal(stats.status, 200);
    assert.equal(body.rejected, 0);
    count += body.products.length;
    pages.push(stats);
    cursor = body.continue;
    assert.ok(pages.length <= Math.ceil(n / 100));
  } while (cursor);
  assert.equal(count, n);
  const totalMs = round(performance.now() - start);
  const exact = await api(url, "/api/v2/products/products/product-0001");
  const legacy = await api(url, "/api/v1/products");
  assert.equal(exact.stats.status, 200);
  assert.equal(legacy.stats.status, n > 100 ? 413 : 200);
  return { pages, totalMs, exact: exact.stats, legacy: legacy.stats };
}

function resident(pid) {
  const status = readFileSync("/proc/" + pid + "/status", "utf8");
  return { rssKiB: Number(status.match(/VmRSS:\s*(\d+)/)[1]), peakKiB: Number(status.match(/VmHWM:\s*(\d+)/)[1]) };
}

async function trial(send, n, rep, phase) {
  out = join(root, phase);
  const server = spawn(phase === "before" ? before : binary, ["-test.run=^TestRegistryScale$"], {
    env: { ...process.env, KHOIST_REGISTRY_SIZE: n }, stdio: ["pipe", "pipe", "inherit"],
  });
  const done = once(server, "exit");
  try {
    const [url] = await once(createInterface({ input: server.stdout }), "line");
    assert.match(url, /^http:\/\/127\.0\.0\.1:\d+$/);
    const start = resident(server.pid);
    const page = await newPage(send, rep === 2);
    if (mode === "keyboard") {
      await send("Browser.grantPermissions", { browserContextId: page.browserContextId, origin: url,
        permissions: ["clipboardReadWrite", "clipboardSanitizedWrite"] });
      await keyboardWalk(page, url, rep);
      await page.close();
      return;
    }
    const ui = await phone(page, url, n, rep);
    await page.close();
    const screen = resident(server.pid);
    const api = await apiTrial(url, n);
    if (check) {
      assert.equal(api.pages.length, 10);
      assert.ok(api.pages.every(p => p.wire <= 10000 && p.decoded <= 130000));
      assert.ok(api.exact.wire <= 1024);
    }
    const end = resident(server.pid);
    const result = { n, rep, ui, api, server: { start, screen, end } };
    save(n + "-" + rep + ".json", result);
    console.log(phase, n, rep, ui.firstMs, ui.lateMs, api.totalMs, end.peakKiB);
  } finally {
    server.stdin.end("\n");
    const [status] = await done;
    assert.equal(status, 0);
  }
}

async function phone(page, url, n, rep) {
  const { call, evaluate, wait } = page;
  const capture = async name => {
    if (n !== 1000 || rep > 2 || check) return;
    const { data } = await call("Page.captureScreenshot", { format: "png" });
    writeFileSync(join(out, name + (rep === 1 ? "-light" : "-dark") + ".png"), Buffer.from(data, "base64"));
  };
  const paint = () => evaluate("new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => r(performance.now()))))");
  const timed = async (act, goal) => {
    const begin = await evaluate("performance.now()");
    await evaluate(act);
    await wait(goal);
    return round(await paint() - begin);
  };
  const field = (id, value) => `(() => {const e=document.getElementById('` + id +
    `');e.value='` + value + `';e.dispatchEvent(new Event(e.tagName==='SELECT'?'change':'input',{bubbles:true}));})()`;
  const card = "document.querySelector('.product-card')";
  const rows = "document.querySelectorAll('.product-card').length";
  await call("Page.navigate", { url });
  await wait("window.firstCard > 0");
  const info = await evaluate(`({
    firstMs: Math.round(window.firstCard), rows: document.querySelectorAll('.product-card').length,
    requests: performance.getEntriesByType('resource').map(e => ({
      path: new URL(e.name).pathname, wire: e.encodedBodySize, decoded: e.decodedBodySize,
    })), html: performance.getEntriesByType('navigation')[0].encodedBodySize,
    hasSearch: !!document.querySelector('#owner-filter')
  })`);
  await capture("inventory");
  await call("HeapProfiler.collectGarbage");
  info.heap = (await call("Runtime.getHeapUsage")).usedSize;
  const initial = Math.min(n, 16);
  assert.equal(info.rows, initial);
  const total = info.hasSearch ? n : initial;
  const matches = period => rows + "===" + Math.min(16, Math.ceil(total / period));
  info.searchMs = await timed(field("product-search", "Harbour"), matches(5) +
    " && [...document.querySelectorAll('.product-card')].every(e=>e.innerText.includes('Harbour'))");
  info.filterMs = await timed(field("readiness-filter", "unready"), matches(35) +
    " && [...document.querySelectorAll('.product-card')].every(e=>e.dataset.ready==='false')");
  info.openMs = await timed(card + ".click()", "document.activeElement.id === 'interaction-title'");
  info.reason = await evaluate("document.getElementById('readiness-detail').innerText");
  await capture("detail");
  if (info.hasSearch) {
    assert.match(info.reason, /connector/i);
    assert.ok(await evaluate("!!document.querySelector('.copy-api')"));
    await evaluate("document.querySelector('#interfaces-detail').scrollIntoView()");
    await paint();
    await capture("connect");
  }
  await evaluate("history.back()");
  await wait("!location.search && document.querySelector('#product-metadata').hidden");
  await evaluate("document.querySelector('#clear-filters').click()");
  await wait(rows + "===" + initial);
  const drawn = await evaluate("window.cardAdds");
  for (let i = 1; i < 3 && i * 16 < n; i++) {
    await evaluate("document.querySelector('#load-more').click()");
    await wait(rows + "===" + Math.min(n, (i + 1) * 16));
  }
  info.loaded = await evaluate(rows);
  info.reloadDraws = await evaluate("window.cardAdds") - drawn;
  if (check && info.hasSearch) {
    await evaluate("document.querySelector('#load-more').click()");
    await wait(rows + "===16 && " + card + ".dataset.key.endsWith('0049')");
    await evaluate("document.querySelector('#previous-products').click()");
    await wait(rows + "===48 && " + card + ".dataset.key.endsWith('0001')");
  }
  const start = await evaluate("performance.now()");
  await evaluate(field("product-search", "Estuary"));
  if (info.hasSearch || n <= info.loaded) {
    await wait(rows + "===1 && " + card + ".innerText.includes('Estuary')");
    info.lateMs = round(await paint() - start);
  } else {
    await wait(rows + "===0");
    info.lateMs = null;
  }
  info.totalRowsDrawn = await evaluate("window.cardAdds");
  if (info.hasSearch) {
    info.ownerMs = await timed(field("product-search", "") + ";" + field("owner-filter", "Tidal research"),
      rows + "===1 && " + card + ".innerText.includes('Tidal research')");
    info.kindMs = await timed(field("owner-filter", "") + ";" + field("kind-filter", "GraphQL"),
      rows + "===" + Math.min(16, n / 5 + 1) + " && " + card + ".innerText.includes('River depth')");
    await paint();
    await capture("filtered");
  }
  info.resources = await evaluate("performance.getEntriesByType('resource').map(e => ({" +
    "path:new URL(e.name).pathname+new URL(e.name).search,wire:e.encodedBodySize,decoded:e.decodedBodySize}))");
  if (info.hasSearch && n <= initial)
    assert.ok(!info.resources.some(e => e.path.startsWith("/api/v2/search?")), "Unnecessary remote search");
  info.peakRows = await evaluate("window.peakCards");
  info.firstBytes = info.html + info.requests.reduce((sum, e) => sum + e.wire, 0);
  if (check) {
    assert.equal(info.hasSearch, true);
    assert.ok(info.firstBytes <= 36000, "Initial transfer exceeded 36 kB");
    assert.ok(info.requests.length <= 8);
    assert.ok(info.peakRows <= 48);
    assert.ok(info.reloadDraws <= 32);
    const searches = info.resources.filter(e => e.path.startsWith("/api/v2/search?"));
    assert.equal(searches.length, 5);
    assert.ok(searches.every(e => e.wire <= 4096 && e.decoded <= 32768));
    assert.equal(info.resources.filter(e => e.path.startsWith("/api/v2/products?")).length, 5);
    assert.equal(info.resources.filter(e => e.path.startsWith("/api/v2/products/")).length, 1);
    assert.ok(info.resources.filter(e => e.path !== "/favicon.ico").length <= 17);
    assert.ok(info.resources.filter(e => e.path === "/favicon.ico").every(e => !e.wire));
  }
  await call("HeapProfiler.collectGarbage");
  info.finalHeap = (await call("Runtime.getHeapUsage")).usedSize;
  return info;
}

// Use a fresh mobile tab and real key events. Only read the expected fictional
// value after Chromium confirms that the explicit copy action succeeded.
async function keyboardWalk(page, url, rep) {
  const { call, evaluate, wait } = page;
  const key = async (value, reverse = false) => {
    const code = { Tab: 9, Enter: 13 }[value] || value.toUpperCase().charCodeAt(0);
    const params = { key: value, windowsVirtualKeyCode: code, modifiers: reverse ? 8 : 0 };
    await call("Input.dispatchKeyEvent", { ...params, type: "keyDown",
      text: value.length === 1 ? value : value === "Enter" ? "\r" : "" });
    await call("Input.dispatchKeyEvent", { ...params, type: "keyUp" });
  };
  const tabTo = async (selector, reverse = false) => {
    for (let i = 0; i < 12; i++) {
      if (await evaluate("document.activeElement.matches('" + selector + "')")) return;
      await key("Tab", reverse);
    }
    throw new Error("Keyboard could not reach " + selector);
  };
  const title = "document.activeElement.id === 'interaction-title'";
  const selected = "document.activeElement.dataset.key";
  const records = [];
  const names = async expected => {
    const tree = await call("Accessibility.getFullAXTree");
    const exposed = tree.nodes.filter(e => !e.ignored && e.name?.value).map(e => e.name.value);
    for (const label of expected) {
      const match = exposed.find(s => s.includes(label));
      assert.ok(match, "Missing accessible name " + label);
      records.push(match);
    }
  };
  await call("Page.navigate", { url });
  await wait("window.firstCard > 0");
  await names(["Search products", "Owner", "Output kind", "Readiness", "products/product-0001"]);
  await tabTo("#product-search");
  for (const c of "estuary") await key(c);
  const last = "document.querySelector('.product-card')?.dataset.key === 'products/product-1000'";
  await wait(last);
  await tabTo("#owner-filter");
  for (const c of "tidal") await key(c);
  await wait(last);
  await tabTo("#kind-filter");
  await key("g");
  await wait(last + " && document.activeElement.value === 'GraphQL'");
  await tabTo(".product-card");
  const y = await evaluate("scrollY");
  await key("Enter");
  await wait(title);
  await names(["Back to products", "Copy API URL for observations"]);
  await tabTo(".copy-api");
  await key("Enter");
  await wait("document.getElementById('copy-status').innerText.includes('copied')");
  assert.equal(await evaluate("navigator.clipboard.readText()"), "https://harbour.example.test/product-1000");
  await tabTo("#back-to-products", true);
  await key("Enter");
  await wait(selected + " === 'products/product-1000'");
  const restored = await evaluate("({y:scrollY,filters:['product-search','owner-filter','kind-filter']" +
    ".map(k=>document.getElementById(k).value)})");
  assert.ok(Math.abs(restored.y - y) < 2);
  assert.deepEqual(restored.filters, ["estuary", "tidal", "GraphQL"]);
  await tabTo("#clear-filters", true);
  await key("Enter");
  await wait("document.querySelector('.product-card')?.dataset.key === 'products/product-0001'");
  await tabTo(".product-card");
  await key("Enter");
  await wait(title);
  const reason = await evaluate("document.getElementById('readiness-detail').innerText");
  assert.match(reason, /connector/i);
  assert.ok(await evaluate("document.documentElement.scrollWidth <= innerWidth"));
  const scheme = rep === 1 ? "light" : "dark";
  save("keyboard-" + scheme + ".json", { scheme, names: records, y, restored, copied: true, reason });
  console.log("Keyboard checks passed", scheme);
}

// Start a fresh browser for each sample to keep throttling, client caches
// and memory isolated. Browser startup is outside the navigation timings.
async function sample(n, rep, phase) {
  const { browser, send } = chromium();
  const stopped = once(browser, "exit");
  try {
    if (out === root && !existsSync(join(root, "environment.json"))) {
      save("environment.json", { chrome: (await send("Browser.getVersion")).product,
        node: process.version, go: execFileSync("go", ["version"], { encoding: "utf8" }).trim(),
        cpu: readFileSync("/proc/cpuinfo", "utf8").match(/model name\s*:\s*([^\n]+)/)?.[1],
        viewport: "390x844", dpr: 2, uploadBytesPerSecond: check ? null : 93750,
        gomaxprocs: process.env.GOMAXPROCS, mode, cpuRate: check ? 1 : 4, latencyMs: check ? 0 : 150,
        downloadBytesPerSecond: check ? null : 200000 });
    }
    await trial(send, n, rep, phase);
    await send("Browser.close");
  } finally {
    if (browser.exitCode === null) browser.kill();
    await stopped;
  }
}

try {
  if (!process.env.KHOIST_REGISTRY_BINARY) execFileSync("go",
    ["test", "-c", "-buildvcs=false", "-tags=scale", "-o", binary, "./internal/registry"], { stdio: "inherit" });
  const repetitions = check ? [1] : mode === "keyboard" ? [1, 2] : [1, 2, 3];
  const sizes = check || mode === "keyboard" ? [1000] : [10, 100, 1000, 5000];
  for (const rep of repetitions) {
    for (const [i, n] of sizes.entries()) {
      // Alternate the order to share the effects of host load across both builds.
      const phases = (rep + i) % 2 ? ["before", "after"] : ["after", "before"];
      for (const phase of mode === "compare" ? phases : [""]) await sample(n, rep, phase);
    }
  }
} finally {
  rmSync(work, { recursive: true, force: true });
}
