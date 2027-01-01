import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, resolve } from 'node:path';
import { test } from 'node:test';
import { cli } from './parse-job.mjs';
import { checkProfile } from './profile.mjs';

const page = readFileSync(new URL('../src/content/docs/reference/commands.md', import.meta.url), 'utf8');

test('tldr command paths and options appear in the Alpha 3 or later help', t => {
  const help = (...path) => execFileSync(cli, ['help', ...path], { encoding: 'utf8' });
  if (!help('job').includes('retry-publish')) return t.skip('Pages target Alpha 3 and later');
  const submitHelp = help('submit');
  const scripts = submitHelp.includes('--gpu-cards');
  const runtime = /^  runtime\s/m.test(help());
  const directory = new URL('../../tldr/pages/linux/', import.meta.url);
  const files = readdirSync(directory).filter(f => f.endsWith('.md'));
  for (const file of files) {
    const source = readFileSync(new URL(file, directory), 'utf8');
    for (const [, topic] of source.matchAll(/\btldr (gdac[ a-z-]*)`/g)) {
      assert.ok(files.includes(topic.replaceAll(' ', '-') + '.md'), topic);
    }
    // Only query help. Never execute example commands or their redirections.
    for (const [, description, line] of source.matchAll(/^- (.+):\n\n`gdac (.+)`$/gm)) {
      if (!scripts && description.includes('(Alpha 4)')) continue;
      if (description.includes('(Beta 1)')) {
        if (line.startsWith('runtime ') ? !runtime : !submitHelp.includes('--gpu-same-as')) continue;
      }
      const args = line.replace(/^(?:--json |--(?:via|request-id) \S+ )+/, '');
      const path = args.match(/^[a-z][a-z-]*(?: [a-z][a-z-]*)*/)[0].split(' ');
      // The network create alias directs readers to init for its options.
      const usage = help(...path) + (path.join(' ') === 'network create' ? help('init') : '');
      for (const option of args.matchAll(/--[a-z-]+/g)) {
        assert.ok(usage.includes(option[0]), file + ' ' + line);
      }
    }
  }
});

test('command tables match the CLI help index and its groups', () => {
  // Only read built-in help. The Markdown rows may describe destructive actions.
  const groups = ['node', 'network', 'package', 'template', 'runtime'];
  function commands(...path) {
    const help = execFileSync(cli, ['help', ...path], { encoding: 'utf8' });
    const names = [...help.matchAll(/^  ([a-z-]+)\s+/gm)].map(m => m[1]);
    // Alpha 1 and Alpha 2 have "job JOB" but no nested job actions.
    if (path[0] !== 'job') assert.ok(names.length, `No commands in gdac help ${path.join(' ')}`);
    return names;
  }

  const expected = commands().flatMap(name => groups.includes(name)
    ? commands(name).map(action => `${name} ${action}`)
    : [name]);
  const jobActions = commands('job');
  expected.push(...jobActions.map(action => `job ${action}`));
  const submitHelp = execFileSync(cli, ['help', 'submit'], { encoding: 'utf8' });
  checkProfile(jobActions.includes('export'), submitHelp.includes('--gpu-cards'), submitHelp.includes('--gpu-same-as'), () =>
    JSON.parse(execFileSync(cli, ['--json', '--version'], { encoding: 'utf8' })));
  const [alphaDocs, betaDocs] = page.split('\n## Added in Beta 1\n');
  const [common, added] = alphaDocs.split('\n## Added in Alpha 3\n');
  assert.ok(added, 'Missing Alpha 3 command table');
  assert.ok(betaDocs, 'Missing Beta 1 command table');
  const setup = expected.includes('runtime setup');
  if (['beta.1', 'development'].includes(process.env.GDAC_TEST_PROFILE)) {
    assert.ok(setup, 'Missing runtime setup');
  }
  if (process.env.GDAC_TEST_PROFILE?.startsWith('alpha')) assert.ok(!setup, 'Unexpected runtime setup');
  if (setup) {
    const usage = (...path) => execFileSync(cli, ['help', ...path], { encoding: 'utf8' });
    const guide = readFileSync(new URL('../src/content/docs/guides/runtime-setup.md', import.meta.url), 'utf8');
    const check = usage('runtime', 'check');
    for (const flag of ['--dir', '--all', '--json']) {
      for (const source of [check, betaDocs, guide]) assert.ok(source.includes(flag), flag);
    }
    for (const source of [usage('node', 'allow-unsandboxed'), betaDocs, guide]) {
      assert.ok(source.includes('gdac node allow-unsandboxed on'));
    }
    assert.ok(guide.includes('gdac --json runtime check native'));
    assert.match(usage('runtime', 'setup'), /runtime setup NAME/);
  }
  const source = setup ? page : jobActions.length ? alphaDocs : common;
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
      assert.ok(added.includes(`node roots ${action}`));
    }
  }
});

test('Alpha 4 client and daemon report the same build offline', t => {
  const home = mkdtempSync(resolve(tmpdir(), 'gdac-docs-version-'));
  t.after(() => rmSync(home, { recursive: true, force: true }));
  const read = (bin, ...args) => execFileSync(bin, args, {
    env: { HOME: home, GDAC_ROOT: home }, encoding: 'utf8', timeout: 5000,
  });
  if (!read(cli, 'help', 'submit').includes('--gpu-cards')) return t.skip('requires Alpha 4 or later');
  const daemon = resolve(dirname(cli), 'gdacd');
  const version = bin => JSON.parse(read(bin, '--json', '--version'));
  const client = version(cli);
  const server = version(daemon);
  assert.equal(typeof client.version, 'string');
  assert.equal(typeof client.revision, 'string');
  assert.equal(typeof client.modified, 'boolean');
  for (const key of ['version', 'revision', 'modified']) assert.equal(server[key], client[key]);
  for (const bin of [cli, daemon]) {
    const report = read(bin, '--version');
    assert.ok(report.includes(client.version));
    if (client.version.startsWith('v')) assert.ok(report.includes(client.revision));
  }
  const help = read(daemon, '--help');
  for (const option of ['--dir', '--version', 'gdac start', 'gdac stop']) assert.ok(help.includes(option));
  assert.deepEqual(readdirSync(home), []);
});

test('the resource flag table matches both check and submit', t => {
  const help = command => execFileSync(cli, ['help', command], { encoding: 'utf8' });
  const submit = help('submit');
  const check = help('check');
  assert.equal(check.includes('--gpu-cards'), submit.includes('--gpu-cards'));
  assert.equal(check.includes('--gpu-same-as'), submit.includes('--gpu-same-as'));
  if (!submit.includes('--gpu-cards')) return t.skip('requires Alpha 4 or later');
  const ref = readFileSync(new URL('../src/content/docs/reference/job-file.md', import.meta.url), 'utf8');
  const table = ref.split('### Resource flags (Alpha 4)')[1]
    .split('\n').filter(line => line.startsWith('|'))
    .filter(line => submit.includes('--gpu-same-as') || !line.includes('(Beta 1)')).join('\n');
  const flags = source => [...new Set(source.match(/--(?:ram|vram|(?:prefer-)?(?:gpu|node)-[a-z-]+)\b/g))].sort();
  assert.ok(flags(table).length > 0);
  for (const usage of [check, submit]) assert.deepEqual(flags(usage), flags(table));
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
  if (/^  runtime\s/m.test(help())) {
    for (const token of ['allow_unsandboxed', 'runtime check', 'runtimes.native.status']) {
      assert.ok(skill.includes(token), token);
    }
  }
  const hasWorkloads = help('job').includes('retry-publish');
  for (const [path, token] of [
    ['node', 'max-cpu-only-jobs'], ['node', 'roots'], ['node', 'storage-limit'],
    ['check', '--publish'], ['submit', '--publish'], ['package', 'export'],
  ]) {
    assert.equal(help(path).includes(token), hasWorkloads, path + ' ' + token);
  }
  for (const command of ['package link', 'package inspect', 'fetch', 'check', 'submit',
    ...(/^  runtime\s/m.test(help()) ? ['runtime setup', 'runtime check'] : []),
    ...(hasWorkloads ? ['node storage', 'node roots', 'job export', 'package export', 'job retry-publish'] : []),
  ]) {
    const usage = help(...command.split(' ')).split('\n')[0];
    assert.ok(usage.startsWith('Usage: gdac ' + command), usage);
    assert.ok(skill.includes(command + ' '), command);
  }
});
