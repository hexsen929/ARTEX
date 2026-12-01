// Loaded only in the per-run MCP child. The saved MCP and installed package are
// left intact; its CDP token is revoked by ARTEX when the run ends.
import { createRequire } from 'node:module';
import { readFileSync, realpathSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { pathToFileURL } from 'node:url';

export function sharedBrowserDiscoveryFetch(originalFetch, endpoint) {
  const discovery = new URL(endpoint);
  if (!['ws:', 'wss:'].includes(discovery.protocol) || !/^\/cdp\/[a-f0-9]+\/devtools\/browser$/.test(discovery.pathname)) {
    throw new Error('Invalid ARTEX shared browser endpoint');
  }
  discovery.protocol = discovery.protocol === 'wss:' ? 'https:' : 'http:';
  discovery.pathname = discovery.pathname.replace(/\/devtools\/browser$/, '/json/version');
  return function (input, init) {
    const address = input instanceof Request ? input.url : String(input);
    const requested = new URL(address);
    // js-reverse resolves /json/version from the origin, discarding the token
    // path. Restore it only for this one server and discovery resource. The
    // CDP proxy continues requiring its token on HTTP and WebSocket requests.
    if (requested.origin === discovery.origin && requested.pathname === '/json/version') {
      const routed = input instanceof Request ? new Request(discovery, input) : discovery;
      return originalFetch.call(this, routed, init);
    }
    return originalFetch.call(this, input, init);
  };
}

const installed = Symbol.for('artex.sharedBrowser.puppeteer');

export function sharePuppeteerBrowser(puppeteer, endpoint) {
  if (puppeteer[installed]) return;
  if (typeof puppeteer.connect !== 'function') throw new Error('JSHook Puppeteer has no CDP connect method');
  const connect = puppeteer.connect.bind(puppeteer);
  const borrow = async (options = {}) => {
    const browser = await connect({
      browserWSEndpoint: endpoint,
      defaultViewport: options.defaultViewport ?? null,
      ...(options.protocolTimeout ? { protocolTimeout: options.protocolTimeout } : {}),
    });
    const disconnect = browser.disconnect.bind(browser);
    // A shared-browser MCP owns its connection, never the Chromium process.
    // This also covers JSHook's nested workflows and shutdown/idle cleanup.
    Object.defineProperties(browser, {
      close: { configurable: true, value: async () => { await disconnect(); } },
      process: { configurable: true, value: () => null },
    });
    return browser;
  };
  puppeteer.launch = borrow;
  puppeteer.connect = borrow;
  Object.defineProperty(puppeteer, installed, { value: true });
}

export async function installJSHookBridge(entry, endpoint) {
  if (!entry) return false;
  const main = realpathSync(entry);
  let directory = dirname(main);
  let isJSHook = false;
  for (;;) {
    try {
      const pkg = JSON.parse(readFileSync(join(directory, 'package.json'), 'utf8'));
      if (pkg.name === '@jshookmcp/jshook') { isJSHook = true; break; }
    } catch (error) {
      if (error.code !== 'ENOENT' && error.code !== 'ENOTDIR') throw error;
    }
    const parent = dirname(directory);
    if (parent === directory) break;
    directory = parent;
  }
  // NODE_OPTIONS is also inherited by npx. Wait for the real package process;
  // never try to load its browser library into npm or unrelated subprocesses.
  if (!isJSHook) return false;
  const require = createRequire(pathToFileURL(main));
  const module = await import(pathToFileURL(resolveImportEntry(require, 'rebrowser-puppeteer-core')).href);
  sharePuppeteerBrowser(module.default ?? module, endpoint);
  return true;
}

function importCondition(value) {
  if (typeof value === 'string') return value;
  if (Array.isArray(value)) return value.map(importCondition).find(Boolean);
  if (value && typeof value === 'object') {
    for (const [condition, target] of Object.entries(value)) {
      if (['node', 'import', 'default'].includes(condition)) {
        const result = importCondition(target);
        if (result) return result;
      }
    }
  }
}

function resolveImportEntry(require, name) {
  const resolved = require.resolve(name);
  let directory = dirname(resolved);
  for (;;) {
    try {
      const pkg = JSON.parse(readFileSync(join(directory, 'package.json'), 'utf8'));
      if (pkg.name === name) {
        // createRequire.resolve selects CommonJS, while JSHook dynamically
        // imports ESM. Patch that exact ESM instance, not its unused CJS twin.
        const target = importCondition(pkg.exports?.['.'] ?? pkg.exports);
        return target ? join(directory, target) : resolved;
      }
    } catch (error) {
      if (error.code !== 'ENOENT' && error.code !== 'ENOTDIR') throw error;
    }
    const parent = dirname(directory);
    if (parent === directory) return resolved;
    directory = parent;
  }
}

const endpoint = process.env.ARTEX_SHARED_BROWSER_CDP_ENDPOINT;
if (endpoint) {
  if (process.env.ARTEX_SHARED_BROWSER_ADAPTER === 'js-reverse') {
    globalThis.fetch = sharedBrowserDiscoveryFetch(globalThis.fetch, endpoint);
  } else if (process.env.ARTEX_SHARED_BROWSER_ADAPTER === 'jshook') {
    await installJSHookBridge(process.argv[1], endpoint);
  }
}
