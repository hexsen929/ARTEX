import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, readFileSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';
import { test } from 'node:test';
import { sharedBrowserDiscoveryFetch, sharePuppeteerBrowser, installJSHookBridge } from './sharedbrowser_bridge.mjs';

const endpoint = 'ws://127.0.0.1:9222/cdp/0123456789abcdef/devtools/browser';

test('js-reverse discovery retains per-run authentication without changing other fetches', async () => {
  const requests = [];
  const original = async (input, init) => { requests.push([input, init]); return 'ok'; };
  const fetch = sharedBrowserDiscoveryFetch(original, endpoint);
  const options = { headers: { 'X-Fixture': 'synthetic' } };
  assert.equal(await fetch('http://127.0.0.1:9222/json/version', options), 'ok');
  assert.equal(String(requests[0][0]), 'http://127.0.0.1:9222/cdp/0123456789abcdef/json/version');
  assert.equal(requests[0][1], options);
  const request = new Request('http://127.0.0.1:9222/json/version', options);
  await fetch(request);
  assert.equal(requests[1][0].url, 'http://127.0.0.1:9222/cdp/0123456789abcdef/json/version');
  assert.equal(requests[1][0].headers.get('X-Fixture'), 'synthetic');
  for (const url of ['http://127.0.0.1:9555/json/version', 'https://example.invalid/json/version', 'http://127.0.0.1:9222/api/other']) {
    await fetch(url);
    assert.equal(requests.at(-1)[0], url);
  }
  assert.throws(() => sharedBrowserDiscoveryFetch(original, 'ws://example.invalid/debug'), /Invalid OpenAI/);
});

test('JSHook launch and explicit connect borrow the shared browser; cleanup only disconnects', async () => {
  const connections = [];
  let disconnects = 0;
  let closes = 0;
  const puppeteer = {
    launch() { throw new Error('private browser must never launch'); },
    async connect(options) {
      connections.push(options);
      return {
        async disconnect() { disconnects++; },
        async close() { closes++; },
        process() { return { pid: 1234 }; },
      };
    },
  };
  sharePuppeteerBrowser(puppeteer, endpoint);
  sharePuppeteerBrowser(puppeteer, endpoint);
  const browser = await puppeteer.launch({ executablePath: '/synthetic/chromium', protocolTimeout: 4000 });
  assert.equal(connections[0].browserWSEndpoint, endpoint);
  assert.equal(connections[0].protocolTimeout, 4000);
  assert.equal(browser.process(), null);
  await browser.close();
  const attached = await puppeteer.connect({ browserURL: 'http://other.invalid:9222' });
  assert.equal(connections[1].browserWSEndpoint, endpoint);
  assert.equal(connections[1].browserURL, undefined);
  await attached.disconnect();
  assert.equal(disconnects, 2);
  assert.equal(closes, 0);
});

test('JSHook preload patches the ESM dependency actually imported by its runtime', async () => {
  const root = mkdtempSync(join(tmpdir(), 'openai-jshook-bridge-'));
  try {
    const entry = join(root, 'dist', 'index.mjs');
    const dependency = join(root, 'node_modules', 'rebrowser-puppeteer-core');
    mkdirSync(dirname(entry), { recursive: true });
    mkdirSync(dependency, { recursive: true });
    writeFileSync(entry, "export { default, connections, connect } from 'rebrowser-puppeteer-core';\n");
    writeFileSync(join(root, 'package.json'), JSON.stringify({ name: '@jshookmcp/jshook', type: 'module' }));
    writeFileSync(join(dependency, 'package.json'), JSON.stringify({
      name: 'rebrowser-puppeteer-core', type: 'module',
      exports: { '.': { import: './esm.mjs', require: './cjs.cjs' } },
    }));
    writeFileSync(join(dependency, 'cjs.cjs'), 'throw new Error("must not patch unused CommonJS twin");\n');
    writeFileSync(join(dependency, 'esm.mjs'), `
      export const connections = [];
      const puppeteer = {
        launch() { throw new Error('private browser must never launch'); },
        async connect(options) {
          connections.push(options);
          return { disconnect() {}, close() { throw new Error('must not close shared Chromium'); }, process() { return {pid: 1}; } };
        }
      };
      export const connect = puppeteer.connect.bind(puppeteer);
      export default puppeteer;
    `);
    assert.equal(await installJSHookBridge(entry, endpoint), true);
    const module = await import(pathToFileURL(entry).href);
    const browser = await module.default.launch();
    assert.equal(module.connections[0].browserWSEndpoint, endpoint);
    assert.equal(browser.process(), null);
    await browser.close();
    const attached = await module.connect({ browserURL: 'http://other.invalid:9222' });
    assert.equal(module.connections[1].browserWSEndpoint, endpoint);
    await attached.close();
    // Exercise NODE_OPTIONS as used by OpenAI, before the real MCP imports its
    // dependency. No installed MCP or browser is executed by this fixture.
    const source = readSource();
    const preload = '--import=data:text/javascript;base64,' + Buffer.from(source).toString('base64');
    writeFileSync(entry, `
      import puppeteer, { connections, connect } from 'rebrowser-puppeteer-core';
      const browser = await puppeteer.launch();
      if (connections[0].browserWSEndpoint !== process.env.OPENAI_SHARED_BROWSER_CDP_ENDPOINT) throw new Error('wrong CDP endpoint');
      await browser.close();
      const attached = await connect({browserURL: 'http://other.invalid:9222'});
      if (connections[1].browserWSEndpoint !== process.env.OPENAI_SHARED_BROWSER_CDP_ENDPOINT) throw new Error('named connect escaped CDP');
      await attached.close();
      console.log('shared browser preload ready');
    `);
    const output = execFileSync(process.execPath, [entry], {
      encoding: 'utf8',
      env: { ...process.env, NODE_OPTIONS: preload, OPENAI_SHARED_BROWSER_CDP_ENDPOINT: endpoint, OPENAI_SHARED_BROWSER_ADAPTER: 'jshook' },
    });
    assert.match(output, /shared browser preload ready/);
    // The same NODE_OPTIONS preload also runs in npx and must leave npm alone.
    writeFileSync(join(root, 'package.json'), JSON.stringify({ name: 'npm' }));
    assert.equal(await installJSHookBridge(entry, endpoint), false);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

function readSource() { return readFileSync(new URL('./sharedbrowser_bridge.mjs', import.meta.url), 'utf8'); }
