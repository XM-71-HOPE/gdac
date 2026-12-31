import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';
import { checkProfile } from './profile.mjs';

function sample(name) {
  return new URL('../../examples/' + name + '.toml', import.meta.url);
}

// Opt-in. Only our tiny fixtures enter the temporary catalog.
test('a CPU producer supplies one package to a GPU consumer', async t => {
  const { dir, gdac, json, start, ready, completed, run, hasScripts, hasBinding } = network(t);
  const canPublish = gdac('help', 'submit').includes('--publish');
  checkProfile(canPublish, hasScripts, hasBinding, () => json('--version'));
  if (!canPublish) return t.skip('requires Alpha 3 or later');
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '34870');
  await start();
  const ref = 'demo/tokens@1.0.0';
  const producer = join(dir, 'tokenize.toml');
  const consumer = join(dir, 'use-tokens.toml');
  copyFileSync(sample('tokenize'), producer);
  copyFileSync(sample('use-tokens'), consumer);
  const check = ['--json', 'check', consumer, '--details'];
  const missing = () => JSON.parse(run('local', check, 1).stdout).nodes.local.inputs.tokens;
  assert.equal(missing().code, 'missing_local');
  gdac('check', producer);
  assert.deepEqual(json('jobs', '-a') ?? [], []);
  // Make the reservation observable even on machines where the producer
  // would otherwise finish before the check reaches the server.
  gdac('node', 'max-cpu-only-jobs', 'local', '0');
  const disabled = run('local', ['--json', 'check', producer, '--details'], 1);
  assert.equal(JSON.parse(disabled.stdout).nodes.local.code, 'cpu_disabled');
  const request = ['--request-id', randomUUID(), 'submit', producer];
  const { id } = json(...request);
  assert.ok(id);
  assert.equal(json(...request).id, id);
  assert.equal(missing().expected_from[ref], id);
  const train = json('submit', consumer);
  assert.equal(json('jobs', '-a').length, 2);
  gdac('node', 'max-cpu-only-jobs', 'local', '1');
  await completed(id);
  await ready('publication', () => json('job', id).publications[ref].status === 'published');
  const done = await completed(train.id);
  assert.equal(done.inputs.tokens.version, '1.0.0');
  assert.equal(gdac('logs', train.id).trim(), '3');
  for (const [group, target, ...options] of [
    ['job', id, '--path', 'tokens'], ['package', ref, '--node', 'local'],
  ]) {
    const dest = join(dir, group);
    gdac(group, 'export', target, dest, ...options);
    assert.equal(readFileSync(join(dest, 'words.txt'), 'utf8'), 'alpha\nbeta\ngamma\n');
  }
});

test('the link-only path respects node storage and chooses prereleases explicitly', async t => {
  const { dir, gdac, json, start, run, hasScripts, hasBinding } = network(t);
  const hasStorageLimit = gdac('help', 'node').includes('storage-limit');
  checkProfile(hasStorageLimit, hasScripts, hasBinding, () => json('--version'));
  if (!hasStorageLimit) return t.skip('requires Alpha 3 or later');
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '34870');
  await start();
  const node = 'local';
  const source = join(dir, 'dataset');
  mkdirSync(source);
  const original = 'a tiny dataset';
  writeFileSync(join(source, 'validation.txt'), original);
  const roots = () => json('node', 'roots', 'list', '--node', node);
  assert.equal(roots().node, node);
  assert.ok(!roots().roots.some(r => r.path === source));
  gdac('node', 'roots', 'add', source);
  assert.ok(roots().roots.some(r => r.path === source));

  const storage = () => json('node', 'storage', node);
  const before = storage();
  assert.equal(before.node, node);
  assert.equal(before.limit_bytes, null);
  assert.equal(before.over_limit_bytes, 0);
  assert.equal(before.available_bytes, before.filesystem_available_bytes);
  const limit = before.used_bytes + 1;
  gdac('node', 'storage-limit', node, String(limit));
  const capped = storage();
  assert.equal(capped.limit_bytes, limit);
  assert.equal(capped.available_bytes, 1);
  // The import must be refused. Only disposable files in this private test
  // network may be used to exercise a copying command.
  const refused = run(node, ['--json', 'package', 'import', source, 'datasets/project-a@1.2.0'], 1);
  assert.equal(JSON.parse(refused.stderr).error.code, 'storage_limit_exceeded');
  assert.equal(readFileSync(join(source, 'validation.txt'), 'utf8'), original);
  for (const version of ['1.2.0', '1.3.0-alpha.2', '1.3.0-alpha.10', '1.3.0-alpha.11.extra']) {
    gdac('package', 'link', source, 'datasets/project-a@' + version, '--node', node);
  }
  const linked = storage();
  assert.equal(linked.used_bytes, before.used_bytes);
  assert.equal(Object.values(linked.breakdown_bytes).reduce((sum, n) => sum + n, 0), linked.used_bytes);
  const job = join(dir, 'select.toml');
  for (const [constraint, version] of [
    ['1.*.0-alpha.*', '1.3.0-alpha.10'],
    ['1.*.*', '1.2.0'],
    ['>=1.0.0, <2.0.0', '1.2.0'],
    ['>=1.3.0-alpha.2, <2.0.0', '1.3.0-alpha.11.extra'],
  ]) {
    writeFileSync(job, readFileSync(sample('dataset'), 'utf8').replace('>=1.2.0, <2.0.0', constraint));
    const dataset = json('check', job, '--details').nodes.local.inputs.dataset;
    assert.equal(dataset.constraint, constraint);
    assert.equal(dataset.version, version);
  }
  assert.deepEqual(json('jobs', '-a') ?? [], []);
  gdac('node', 'storage-limit', node, 'unlimited');
  assert.equal(storage().limit_bytes, null);
});
