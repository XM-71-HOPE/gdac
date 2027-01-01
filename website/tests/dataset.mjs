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

  // Run the reference example after changing directories. Keep the script
  // fixed here so editing the reference cannot change what the test runs.
  const afterCd = 'cd "$GDAC_INPUTS/dataset" && cat validation.txt > "$GDAC_OUTPUTS/validation.txt"';
  const reference = readFileSync(new URL('../src/content/docs/reference/job-file.md', import.meta.url), 'utf8');
  assert.ok(reference.includes(afterCd));
  const second = join(dir, 'after-cd.toml');
  const spec = readFileSync(example, 'utf8')
    .replace('name = "dataset"', 'name = "after-cd"')
    .replace(/^start = .*$/m, () => 'start = ' + JSON.stringify(afterCd));
  assert.ok(spec.includes(JSON.stringify(afterCd)));
  writeFileSync(second, spec);
  gdac('check', second);
  const changed = json('submit', second);
  await completed(changed.id);
  const exported = join(dir, 'after-cd');
  gdac(...outputCommand, changed.id, exported);
  assert.equal(readFileSync(join(exported, 'validation.txt'), 'utf8'), 'sample-17\n');

  gdac('package', 'import', dataset, 'datasets/project-a@1.4.0');
  const again = json('check', job, '--details').nodes.local;
  assert.equal(again.inputs.dataset.version, '1.4.0');
  assert.equal(json('job', id).inputs.dataset.version, '1.3.0');
});
