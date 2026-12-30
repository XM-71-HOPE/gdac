import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(process.env.GDAC_TEST_ROOT || fileURLToPath(new URL('../../', import.meta.url)));
export const cli = resolve(root, 'bin/gdac');

// Copying a local template validates its job spec without opening a client
// connection, resolving dependencies or executing any command in the file.
export function copyTemplate(t, toml) {
  const home = mkdtempSync(resolve(tmpdir(), 'gdac-docs-template-'));
  t.after(() => rmSync(home, { recursive: true, force: true }));
  const dir = resolve(home, 'templates');
  mkdirSync(dir);
  writeFileSync(resolve(dir, 'example.toml'), toml);
  const result = spawnSync(cli, ['--dir', home, 'template', 'copy', 'example', 'checked'], {
    env: { HOME: home, GDAC_ROOT: home }, encoding: 'utf8', timeout: 5000,
  });
  assert.ifError(result.error);
  if (result.status === 0) assert.equal(readFileSync(resolve(dir, 'checked.toml'), 'utf8'), toml);
  return result;
}
