import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { cli } from './parse-job.mjs';

const page = readFileSync(new URL('../src/content/docs/reference/commands.md', import.meta.url), 'utf8');

test('command tables match the CLI help index and its groups', () => {
  // Only read built-in help. The Markdown rows may describe destructive actions.
  const groups = ['node', 'network', 'package', 'template'];
  function commands(...path) {
    const help = execFileSync(cli, ['help', ...path], { encoding: 'utf8' });
    const names = [...help.matchAll(/^  ([a-z-]+)\s+/gm)].map(m => m[1]);
    // Both alphas have "job JOB" but no nested job actions.
    if (path[0] !== 'job') assert.ok(names.length, `No commands in gdac help ${path.join(' ')}`);
    return names;
  }

  const expected = commands().flatMap(name => groups.includes(name)
    ? commands(name).map(action => `${name} ${action}`)
    : [name]);
  const jobActions = commands('job');
  expected.push(...jobActions.map(action => `job ${action}`));
  const profile = process.env.GDAC_TEST_PROFILE;
  if (profile) {
    assert.ok(['alpha', 'development'].includes(profile), 'Unknown GDAC_TEST_PROFILE');
    assert.equal(jobActions.includes('export'), profile === 'development', 'Wrong GDAC build for this profile');
  }
  const [released, development] = page.split('\n## Development builds\n');
  assert.ok(development, 'Missing development command table');
  const source = jobActions.length ? page : released;
  const rows = [...source.matchAll(/^\| `gdac ([^`]+)` \|/gm)].map(m => m[1]);
  const documented = rows.filter(row => !row.startsWith('--json ')).map(row => {
    const [name, action] = row.split(' ');
    return groups.includes(name) || (name === 'job' && action !== 'JOB') ? `${name} ${action}` : name;
  });
  assert.deepEqual(documented.sort(), expected.sort());
  if (expected.includes('node roots')) {
    const help = execFileSync(cli, ['help', 'node', 'roots'], { encoding: 'utf8' });
    for (const action of ['list', 'add', 'remove']) {
      assert.ok(help.includes(`node roots ${action}`));
      assert.ok(development.includes(`node roots ${action}`));
    }
  }
});

test('retired global --node becomes --via and the package filter stays --node', t => {
  const home = mkdtempSync(resolve(tmpdir(), 'gdac-docs-cli-'));
  t.after(() => rmSync(home, { recursive: true, force: true }));
  const old = '--node desk storage --node rent';
  const current = '--via desk package list --node rent';
  for (const command of [old, current]) assert.ok(page.includes(`gdac ${command}`));
  const result = spawnSync(cli, ['--json', ...old.split(' ')], {
    env: { HOME: home, GDAC_ROOT: home }, encoding: 'utf8', timeout: 5000,
  });
  assert.ifError(result.error);
  assert.ok(result.status > 0);
  assert.equal(result.stdout, '');
  const { error } = JSON.parse(result.stderr);
  assert.equal(error.code, 'retired_syntax');
  assert.ok(error.message.includes(`gdac ${current}`));
});

test('the skill can distinguish the available job, input and storage operations', () => {
  const help = (...path) => execFileSync(cli, ['help', ...path], { encoding: 'utf8' });
  const skill = readFileSync(new URL('../../skills/gdac/SKILL.md', import.meta.url), 'utf8');
  const development = help('job').includes('retry-publish');
  for (const [path, token] of [
    ['node', 'max-cpu-only-jobs'], ['node', 'roots'], ['node', 'storage-limit'],
    ['check', '--publish'], ['submit', '--publish'], ['package', 'export'],
  ]) {
    assert.equal(help(path).includes(token), development, path + ' ' + token);
  }
  for (const command of ['package link', 'package inspect', 'fetch', 'check', 'submit',
    ...(development ? ['node storage', 'node roots', 'job export', 'package export', 'job retry-publish'] : []),
  ]) {
    const usage = help(...command.split(' ')).split('\n')[0];
    assert.ok(usage.startsWith('Usage: gdac ' + command), usage);
    assert.ok(skill.includes(command + ' '), command);
  }
});
