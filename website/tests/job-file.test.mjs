import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { cli, copyTemplate } from './parse-job.mjs';

const page = readFileSync(new URL('../src/content/docs/reference/job-file.md', import.meta.url), 'utf8');
const examples = [...page.matchAll(/^```toml\n([\s\S]*?)^```$/gm)].map(m => m[1]);
const [where, comparison, project] = examples;

test('the dedicated GPU example requests one exclusive GPU and starts CUDA directly', t => {
  const setup = readFileSync(new URL('../src/content/docs/guides/runtime-setup.md', import.meta.url), 'utf8');
  const toml = setup.match(/^```toml\n(name = "check-cuda"\n[\s\S]*?)^```/m)?.[1];
  assert.ok(toml, 'Missing CUDA check');
  const result = copyTemplate(t, toml);
  assert.equal(result.status, 0, result.stderr);
  assert.match(toml, /^count = 1$/m);
  assert.match(toml, /^exclusive = "gpu"$/m);
  assert.match(toml, /^exec python3 /m);
  assert.match(toml, /device="cuda"/);
});

test('the job file reference shows complete, valid TOML examples', t => {
  assert.equal(examples.length, 3);
  for (const toml of [where, project]) {
    const result = copyTemplate(t, toml);
    assert.equal(result.status, 0, result.stderr);
  }
});

test('the GPU comparison in the reference uses a matching client', t => {
  const binding = execFileSync(cli, ['help', 'submit'], { encoding: 'utf8' }).includes('--gpu-same-as');
  assert.match(comparison, /^same_as = "baseline"$/m);
  for (const ref of ['baseline', 'self', '@self']) {
    const result = copyTemplate(t, comparison.replace('same_as = "baseline"', `same_as = "${ref}"`));
    assert.equal(result.status, binding ? 0 : 1, result.stderr);
    if (!binding) assert.match(result.stderr, /same_as/);
  }
});

test('the standalone GDAC skill supplies a valid training job', t => {
  const skill = readFileSync(new URL('../../skills/gdac/SKILL.md', import.meta.url), 'utf8');
  const jobs = [...skill.matchAll(/^```toml\n([\s\S]*?)^```$/gm)];
  assert.ok(jobs.length);
  for (const [, toml] of jobs) {
    const result = copyTemplate(t, toml);
    assert.equal(result.status, 0, result.stderr);
  }
});

test('the job parser rejects incompatible settings in the reference example', t => {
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
  const [exact] = bookExamples('working-with-packages.mdx');
  const [range] = bookExamples('packages-and-replicas.mdx');
  const [command, inline, project, probe, , packaged] = bookExamples('setting-up-an-environment.md');
  const locked = inline.replace(/^dependencies = .*$/m, project);
  const [resources] = bookExamples('resources-and-placement.mdx');
  for (const env of [inline, locked, packaged]) {
    for (const main of [command, probe]) {
      for (const inputs of [exact, range + 'code = {name = "projects/a", version = "0.7.1"}']) {
        const example = ['name = "test"', env, resources, inputs, main].join('\n');
        const result = copyTemplate(t, example);
        assert.equal(result.status, 0, result.stderr);
      }
    }
  }
});

test('Alpha 3 job options work only on a matching CLI', t => {
  const hasWorkloads = execFileSync(cli, ['help', 'submit'], { encoding: 'utf8' }).includes('--publish');
  const [shared] = bookExamples('environments.md');
  const change = value => project.replace('>=1.3.0, <2.0.0', value);
  for (const example of [
    readFileSync(new URL('../../examples/tokenize.toml', import.meta.url), 'utf8'),
    examples[0] + '\n' + shared,
    project.replace('runtime = "venv"', 'runtime = "venv"\nwritable = false')
      .replace('project = "code"', 'project = "code"\npython = "3.12"'),
    examples[0].replace('[requires]', 'environment = "envs/train@1.*.*"\n[requires]'),
    change('1.*.0-alpha.*'), change('1.3.0-alpha.x'), change('>=1.1.0-alpha.2, <2.0.0'),
  ]) {
    const result = copyTemplate(t, example);
    assert.equal(result.status, hasWorkloads ? 0 : 1, result.stderr || example);
  }
  for (const value of ['1.x.0', '1.0.0-alpha.0*', '1.0.0+build', '1.0.0-alpha.01', '>=1.*.*']) {
    assert.equal(copyTemplate(t, change(value)).status, 1, value);
  }
});
