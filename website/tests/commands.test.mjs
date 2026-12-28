import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const root = resolve(process.env.GDAC_TEST_ROOT || fileURLToPath(new URL('../../', import.meta.url)));
const cli = resolve(root, 'bin/gdac');
const page = readFileSync(new URL('../src/content/docs/reference/commands.md', import.meta.url), 'utf8');

test('command tables match the CLI help index and its groups', () => {
  // Only read built-in help. The Markdown rows may describe destructive actions.
  const groups = ['node', 'network', 'package', 'template'];
  function commands(...path) {
    const help = execFileSync(cli, ['help', ...path], { encoding: 'utf8' });
    const names = [...help.matchAll(/^  ([a-z-]+)\s+/gm)].map(m => m[1]);
    assert.ok(names.length, `No commands in gdac help ${path.join(' ')}`);
    return names;
  }

  const expected = commands().flatMap(name => groups.includes(name)
    ? commands(name).map(action => `${name} ${action}`)
    : [name]);
  const rows = [...page.matchAll(/^\| `gdac ([^`]+)` \|/gm)].map(m => m[1]);
  const documented = rows.filter(row => !row.startsWith('--json ')).map(row => {
    const [name, action] = row.split(' ');
    return groups.includes(name) ? `${name} ${action}` : name;
  });
  assert.deepEqual(documented.sort(), expected.sort());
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
