import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

const guard = fileURLToPath(new URL('../packaging/local-capabilities/jshook-guard.mjs', import.meta.url));
const wrapper = fileURLToPath(new URL('../skills/shodan/scripts/shodan', import.meta.url));

function guarded(source, environment = {}) {
  return spawnSync(process.execPath, ['--import', guard, '--input-type=module', '-e', source], {
    encoding: 'utf8', timeout: 6000, env: { ...process.env, ...environment },
  });
}

test('jshook guard preserves failure on ordinary uncaught exceptions', () => {
  const result = guarded('setImmediate(() => { throw new Error("synthetic-private-detail"); });');
  assert.equal(result.status, 1);
  assert.match(result.stderr, /uncaught exception/);
  assert.doesNotMatch(result.stderr, /synthetic-private-detail/);
});

test('jshook guard preserves failure on unhandled promise rejections', () => {
  const result = guarded('Promise.reject(new Error("synthetic-private-detail"));');
  assert.equal(result.status, 1);
  assert.match(result.stderr, /unhandled rejection/);
});

test('jshook guard detects a lost MCP stdout transport', () => {
  const result = guarded('process.stdout.emit("error", Object.assign(new Error("synthetic"), {code:"EPIPE"}));');
  assert.equal(result.status, 74);
  assert.match(result.stderr, /stdout: EPIPE/);
});

test('jshook guard rejects invalid memory configuration', () => {
  const result = guarded('', { JSHOOK_GUARD_RSS_MB: 'not-a-number' });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Invalid JSHOOK_GUARD_RSS_MB/);
});

test('Shodan wrapper rejects missing key before any query', () => {
  const result = spawnSync('bash', [wrapper, 'host', '127.0.0.1'], {
    encoding: 'utf8', timeout: 6000, env: { ...process.env, SHODAN_API_KEY: '' },
  });
  assert.equal(result.status, 2);
  assert.match(result.stderr, /SHODAN_API_KEY is required/);
  assert.equal(result.stdout, '');
});
