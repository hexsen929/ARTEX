// Loaded only in the per-run MCP child. The saved MCP and installed package are
// left intact; its CDP token is revoked by OpenAI when the run ends.
import { register } from 'node:module';
import { readFileSync, realpathSync } from 'node:fs';
import { dirname, join } from 'node:path';

export function sharedBrowserDiscoveryFetch(originalFetch, endpoint) {
  const discovery = new URL(endpoint);
  if (!['ws:', 'wss:'].includes(discovery.protocol) || !/^\/cdp\/[a-f0-9]+\/devtools\/browser$/.test(discovery.pathname)) {
    throw new Error('Invalid OpenAI shared browser endpoint');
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

const installed = Symbol.for('openai.sharedBrowser.puppeteer');
const hookedEntries = new Set();

// Resolve through Node's original import conditions, then expose both default
// and named launch/connect through the bridge. JSHook uses both import forms;
// changing only the default Puppeteer object leaves its named connect unbound.
const jshookLoader = `
  let bridgeURL, endpoint;
  export function initialize(data) { ({ bridgeURL, endpoint } = data); }
  export async function resolve(specifier, context, nextResolve) {
    const resolved = await nextResolve(specifier, context);
    if (specifier !== 'rebrowser-puppeteer-core') return resolved;
    const source = [
      'import puppeteer from ' + JSON.stringify(resolved.url) + ';',
      'import { sharePuppeteerBrowser } from ' + JSON.stringify(bridgeURL) + ';',
      'sharePuppeteerBrowser(puppeteer, ' + JSON.stringify(endpoint) + ');',
      'export * from ' + JSON.stringify(resolved.url) + ';',
      'export const connect = (...args) => puppeteer.connect(...args);',
      'export const launch = (...args) => puppeteer.launch(...args);',
      'export default puppeteer;',
    ].join('\\n');
    return { url: 'data:text/javascript;base64,' + Buffer.from(source).toString('base64'), shortCircuit: true };
  }
`;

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
  if (!hookedEntries.has(main)) {
    register('data:text/javascript;base64,' + Buffer.from(jshookLoader).toString('base64'), {
      parentURL: import.meta.url,
      data: { bridgeURL: import.meta.url, endpoint },
    });
    hookedEntries.add(main);
  }
  return true;
}

const endpoint = process.env.OPENAI_SHARED_BROWSER_CDP_ENDPOINT;
if (endpoint) {
  if (process.env.OPENAI_SHARED_BROWSER_ADAPTER === 'js-reverse') {
    globalThis.fetch = sharedBrowserDiscoveryFetch(globalThis.fetch, endpoint);
  } else if (process.env.OPENAI_SHARED_BROWSER_ADAPTER === 'jshook') {
    await installJSHookBridge(process.argv[1], endpoint);
  }
}
