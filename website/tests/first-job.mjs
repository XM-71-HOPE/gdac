import assert from 'node:assert/strict';
import { copyFileSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';

const example = new URL('../../examples/hello.toml', import.meta.url);

test('Beta 1 follows a completed job by ID using the job file reference', async t => {
  const { dir, gdac, json, start, completed, hasBinding } = network(t);
  if (!hasBinding) return t.skip('requires Beta 1 or later');
  const ref = readFileSync(new URL('../src/content/docs/reference/job-file.md', import.meta.url), 'utf8');
  const toml = ref.match(/^```toml\n(name = "comparison"\n[\s\S]*?)^```$/m)?.[1];
  assert.ok(toml, 'Missing comparison job in the job file reference');
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '29870');
  await start();
  const { id } = json('submit', '--name', 'baseline', '--ram', '1GiB',
    '--vram', '1GiB', '--gpu-same-as', 'self', '--', 'true');
  const first = (await completed(id)).attempts[0];
  assert.equal(first.gpus.length, 1);
  const path = join(dir, 'comparison.toml');
  writeFileSync(path, toml.replaceAll('baseline', id));
  gdac('check', path);
  assert.equal(json('jobs', '-a').length, 1);
  const follow = (await completed(json('submit', path).id)).attempts[0];
  assert.equal(follow.node, first.node);
  assert.deepEqual(follow.gpus, first.gpus);
});

test('Alpha 4 checks, submits and exports one shell script from the command reference', async t => {
  const { dir, gdac, json, start, completed, hasScripts } = network(t);
  if (!hasScripts) return t.skip('requires Alpha 4 or later');
  const script = 'pwd > outputs/where.txt';
  const ref = readFileSync(new URL('../src/content/docs/reference/commands.md', import.meta.url), 'utf8');
  for (const action of ['check', 'submit']) {
    assert.ok(ref.includes(`gdac ${action} --ram 1GiB -- '${script}'`));
  }
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '29870');
  await start();
  const args = ['--ram', '1GiB', '--', script];
  gdac('check', ...args);
  assert.deepEqual(json('jobs', '-a') ?? [], []);
  const submit = () => json('--request-id', 'docs-script', 'submit', ...args);
  const { id } = submit();
  await completed(id);
  assert.equal(submit().id, id);
  assert.equal(json('jobs', '-a').length, 1);
  const result = join(dir, 'result');
  gdac('job', 'export', id, result);
  const where = readFileSync(join(result, 'where.txt'), 'utf8');
  assert.match(where, /^\/[^\n]*\n$/);
  if (json('--version').version === 'v0.1.0-alpha.4') assert.equal(where, '/job\n');
});

// Run only on an explicit request. This starts a local daemon and a real shell.
test('Your First Job writes the same greeting to the log and the exported file', async (t) => {
  const { dir, gdac, json, start, completed, outputCommand } = network(t);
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
  gdac(...outputCommand, id, result);
  const greeting = readFileSync(join(result, 'greeting.txt'), 'utf8');
  assert.equal(greeting, 'Hello from local\n');

  // Old scripts can still use fetch on clients that support job export.
  if (outputCommand[0] === 'job') {
    const legacy = join(dir, 'legacy');
    assert.deepEqual(json('fetch', id, legacy), { job_id: id, directory: legacy });
    assert.equal(readFileSync(join(legacy, 'greeting.txt'), 'utf8'), greeting);
  }
});
