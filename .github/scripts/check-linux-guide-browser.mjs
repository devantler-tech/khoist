import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, join, resolve, sep } from 'node:path';
import { once } from 'node:events';
import puppeteer from 'puppeteer-core';

const dist = resolve(process.argv[2]);
const types = {
  '.html': 'text/html', '.css': 'text/css', '.js': 'text/javascript',
  '.json': 'application/json', '.wasm': 'application/wasm',
};
const server = createServer(async (req, res) => {
  const pathname = new URL(req.url, 'http://127.0.0.1').pathname;
  const file = join(dist, pathname, pathname.endsWith('/') ? 'index.html' : '');
  if (!file.startsWith(`${dist}${sep}`)) {
    res.writeHead(404).end();
    return;
  }
  try {
    const contents = await readFile(file);
    res.writeHead(200, { 'Content-Type': types[extname(file)] || 'application/octet-stream' });
    res.end(contents);
  } catch {
    res.writeHead(404).end();
  }
});
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const origin = `http://127.0.0.1:${server.address().port}`;
let browser;
try {
  browser = await puppeteer.launch({ executablePath: process.argv[3], args: ["--no-sandbox", "--disable-dev-shm-usage"], headless: true });
  const page = await browser.newPage();
  await page.setRequestInterception(true);
  page.on('request', request => request.url().startsWith(origin + '/') || request.url().startsWith('data:') ? request.continue() : request.abort());
  await page.setViewport({ width: 1440, height: 900 });
  await page.goto(origin + '/start/quickstart/');
  await page.keyboard.press('Tab');
  const skipLink = await page.evaluate(() => ({
    text: document.activeElement.textContent,
    target: document.activeElement.getAttribute('href'),
  }));
  assert.match(skipLink.text, /skip to content/i);
  assert.match(skipLink.target, /^#/);
  assert.ok(await page.evaluate(target => document.getElementById(target.slice(1)) !== null, skipLink.target));
  await page.keyboard.press('Enter');
  assert.equal(new URL(page.url()).hash, skipLink.target);
  await page.waitForSelector('button[data-open-modal]:not([disabled])');
  await page.keyboard.down('Control');
  await page.keyboard.press('k');
  await page.keyboard.up('Control');
  await page.waitForSelector('dialog[open] input', { visible: true });
  await page.type('dialog[open] input', 'Check declarations');
  await page.waitForSelector('dialog[open] a[href="/guides/check-declarations/"]', { timeout: 10000 });
  await Promise.all([
    page.waitForNavigation(),
    page.click('dialog[open] a[href="/guides/check-declarations/"]'),
  ]);
  assert.ok(page.url().endsWith('/guides/check-declarations/'));
  for (const width of [1440, 390]) {
    await page.setViewport({ width, height: 900 });
    for (const theme of ['light', 'dark']) {
      for (const route of ['/guides/check-declarations/', '/start/quickstart/']) {
        await page.goto(origin + route);
        const select = 'starlight-theme-select select';
        await page.$eval(select, (element, value) => {
          element.value = value;
          element.dispatchEvent(new Event('change', { bubbles: true }));
        }, theme);
        await page.waitForFunction(value => document.documentElement.dataset.theme === value, {}, theme);
        const result = await page.evaluate(() => ({
          hasCode: [...document.querySelectorAll('pre')].some(element => element.innerText.includes('Linux aarch64') && element.getBoundingClientRect().width > 0),
          documentWidth: document.documentElement.scrollWidth,
        }));
        assert.ok(result.hasCode, `${route} snippet missing in ${theme} at ${width}px`);
        assert.equal(result.documentWidth, width, `${route} should not scroll the page horizontally`);
      }
    }
  }
  process.stdout.write('Keyboard skip, site search and guide navigation passed. Both code blocks remained visible at 390px and 1440px in light and dark themes.\n');
} finally {
  await browser?.close();
  server.close();
}
