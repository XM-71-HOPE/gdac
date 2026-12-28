import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { copyTemplate } from './parse-job.mjs';

const cwd = resolve(process.env.GDAC_TEST_ROOT || fileURLToPath(new URL('../../', import.meta.url)));
const cli = resolve(cwd, 'bin/gdac');
const book = new URL('../src/content/docs/book/', import.meta.url);
const lifecycle = readFileSync(new URL('job-lifecycle.md', book), 'utf8');
const dependencies = readFileSync(new URL('dependencies.md', book), 'utf8');

test('the lifecycle state table covers the states accepted by gdac jobs', () => {
  const help = execFileSync(cli, ['help', 'jobs'], { encoding: 'utf8' });
  const expected = help.match(/^States: (.+)\.$/m)[1].split(', ');
  const table = lifecycle.split('| State | What to check |')[1].split('\n\n')[0];
  const states = table.split('\n').flatMap(line => {
    const cell = line.split('|')[1] || '';
    return Array.from(cell.matchAll(/`([a-z]+)`/g), m => m[1]);
  });
  assert.deepEqual(states.sort(), expected.sort());
});

test('the dependency and command examples parse together and require paired interrupts', t => {
  const snippets = page => Array.from(page.matchAll(/^```toml\n([\s\S]*?)^```$/gm), m => m[1]);
  const conditions = snippets(dependencies);
  const commands = snippets(lifecycle);
  assert.equal(conditions.length, 2);
  assert.equal(commands.length, 1);
  const spec = [
    'name = "example"', ...conditions,
    '[requires]', 'ram = "1 GiB"', '[requires.gpu]', 'vram = "1 GiB"',
    '[requires.package]', 'code = {name = "projects/a", version = "0.7.1"}',
    ...commands,
  ].join('\n');
  const valid = copyTemplate(t, spec);
  assert.equal(valid.status, 0, valid.stderr);
  const invalid = copyTemplate(t, spec.replace(/^resume = .*$/m, ''));
  assert.notEqual(invalid.status, 0);
  assert.match(invalid.stderr, /interrupt and resume/);
});

test('a first-launch running condition rules out interrupting the required job', () => {
  const path = 'examples/nested.json';
  const edit = 's/"id": "render"/"id": "render", "keep_running": ["inference"]/';
  assert.ok(dependencies.includes(`gdac plan ${path}`));
  assert.ok(dependencies.includes(`sed '${edit}' ${path} | gdac plan -`));
  const original = execFileSync(cli, ['plan', '--json', path], { cwd });
  assert.deepEqual(JSON.parse(original).dispatches[0].interrupts, { inference: 'inference-1' });
  const input = execFileSync('sed', [edit, path], { cwd });
  const result = JSON.parse(execFileSync(cli, ['plan', '--json', '-'], { cwd, input }));
  assert.deepEqual(result.dispatches, []);
  assert.ok(result.waiting.render);
  assert.equal(result.nodes.home.target.inference.attempt, 'inference-1');
});
