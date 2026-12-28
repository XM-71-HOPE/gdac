import assert from 'node:assert/strict';
import { copyFileSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';

const example = new URL('../../examples/hello.toml', import.meta.url);

// Run only on an explicit request. This starts a local daemon and a real shell.
test('Your First Job writes the same greeting to the log and the fetched file', async (t) => {
  const { dir, gdac, json, start, completed } = network(t);
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '29870');
  await start();
  // The Alpha 1 pilot archive predates the website's hello example.
  const jobFile = join(dir, 'hello.toml');
  copyFileSync(example, jobFile);
  gdac('check', jobFile);
  assert.deepEqual(json('jobs', '-a') ?? [], []);
  const { id } = json('submit', jobFile);
  await completed(id);
  assert.equal(gdac('logs', id).trim(), 'Hello from local');
  const result = join(dir, 'result');
  gdac('fetch', id, result);
  assert.equal(readFileSync(join(result, 'greeting.txt'), 'utf8'), 'Hello from local\n');
});
