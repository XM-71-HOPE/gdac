import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { copyTemplate } from './parse-job.mjs';

const page = readFileSync(new URL('../src/content/docs/reference/job-file.md', import.meta.url), 'utf8');
const examples = [...page.matchAll(/^```toml\n([\s\S]*?)^```$/gm)].map(m => m[1]);

test('the job file reference shows complete, valid TOML examples', t => {
  assert.equal(examples.length, 2);
  for (const toml of examples) {
    const result = copyTemplate(t, toml);
    assert.equal(result.status, 0, result.stderr);
  }
});

test('the job parser rejects incompatible settings in the reference example', t => {
  const [, project] = examples;
  for (const [line, change, reason] of [
    ['count = 2', 'count = 2\ncards = ["a", "b"]', /cannot be combined with count/],
    ['12 GiB', '12 GB', /invalid memory quantity/],
    ['project = "code"', 'project = "code"\ndependencies = ["numpy"]', /without inline dependencies/],
    ['>=1.3.0, <2.0.0', '1.x', /invalid version constraint/],
    ['resume =', '# resume =', /interrupt and resume must be specified together/],
  ]) {
    const result = copyTemplate(t, project.replace(line, change));
    assert.equal(result.status, 1, change);
    assert.match(result.stderr, reason);
  }
});

function bookExamples(file) {
  const path = new URL('../src/content/docs/book/' + file, import.meta.url);
  return Array.from(readFileSync(path, 'utf8').matchAll(/^```toml\n([\s\S]*?)^```$/gm), m => m[1]);
}

test('the first training job and both placement examples parse as job files', t => {
  const [training] = bookExamples('from-a-command-to-a-job.md');
  const variants = bookExamples('resources-and-placement.mdx');
  assert.equal(variants.length, 2);
  const minimal = variants.map(fragment => 'name = "plan"\n' + fragment + '\n[commands]\nstart = "true"\n');
  for (const job of [training, ...minimal]) {
    const result = copyTemplate(t, job);
    assert.equal(result.status, 0, result.stderr);
  }
});

test('the package and environment settings work with the training command', t => {
  const [inputs] = bookExamples('packages-and-replicas.mdx');
  const [command, inline, project, probe, , packaged] = bookExamples('environments.md');
  const locked = inline.replace(/^dependencies = .*$/m, project);
  const [resources] = bookExamples('resources-and-placement.mdx');
  for (const env of [inline, locked, packaged]) {
    for (const main of [command, probe]) {
      const example = ['name = "test"', env, resources, inputs,
        'code = {name = "projects/a", version = "0.7.1"}', main].join('\n');
      const result = copyTemplate(t, example);
      assert.equal(result.status, 0, result.stderr);
    }
  }
});
