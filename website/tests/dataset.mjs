import assert from 'node:assert/strict';
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';

const example = new URL('../../examples/dataset.toml', import.meta.url);

// Opt in explicitly. This starts a private node and runs a real shell.
test('An imported dataset keeps its validation split when the source changes', async (t) => {
  const { dir, home, gdac, json, start, completed, outputCommand } = network(t);
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '31870');
  await start();
  const dataset = join(home, 'nodes/local/inbox/dataset');
  mkdirSync(dataset, { recursive: true });
  const source = join(dataset, 'validation.txt');
  const ref = 'datasets/project-a@1.3.0';
  writeFileSync(source, 'sample-17\n');
  gdac('package', 'import', dataset, ref);
  writeFileSync(source, 'sample-42\n');
  gdac('package', 'verify', ref);
  const job = join(dir, 'dataset.toml');
  copyFileSync(example, job);
  const check = json('check', job, '--details').nodes.local;
  assert.equal(check.result, 'ready');
  assert.equal(check.inputs.dataset.code, 'local');
  assert.equal(check.inputs.dataset.version, '1.3.0');

  const { id } = json('submit', job);
  await completed(id);
  const result = join(dir, 'result');
  gdac(...outputCommand, id, result);
  assert.equal(readFileSync(join(result, 'validation.txt'), 'utf8'), 'sample-17\n');
  assert.equal(readFileSync(source, 'utf8'), 'sample-42\n');

  gdac('package', 'import', dataset, 'datasets/project-a@1.4.0');
  const again = json('check', job, '--details').nodes.local;
  assert.equal(again.inputs.dataset.version, '1.4.0');
  assert.equal(json('job', id).inputs.dataset.version, '1.3.0');
});
