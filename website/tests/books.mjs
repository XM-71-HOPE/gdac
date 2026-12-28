import assert from 'node:assert/strict';
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';

const example = new URL('../../examples/books.toml', import.meta.url);

// Opt in explicitly. This starts a private node and runs a real shell.
test('An imported package keeps its edition when the source changes', async (t) => {
  const { dir, home, gdac, json, start, completed } = network(t);
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '31870');
  await start();
  const books = join(home, 'nodes/local/inbox/books');
  mkdirSync(books, { recursive: true });
  const source = join(books, 'edition.txt');
  const ref = 'datasets/books@1.3.0';
  writeFileSync(source, 'first edition\n');
  gdac('package', 'import', books, ref);
  writeFileSync(source, 'second edition\n');
  gdac('package', 'verify', ref);
  const job = join(dir, 'books.toml');
  copyFileSync(example, job);
  const check = json('check', job, '--details').nodes.local;
  assert.equal(check.result, 'ready');
  assert.equal(check.inputs.books.code, 'local');
  assert.equal(check.inputs.books.version, '1.3.0');

  const { id } = json('submit', job);
  await completed(id);
  const result = join(dir, 'result');
  gdac('fetch', id, result);
  assert.equal(readFileSync(join(result, 'edition.txt'), 'utf8'), 'first edition\n');
  assert.equal(readFileSync(source, 'utf8'), 'second edition\n');

  gdac('package', 'import', books, 'datasets/books@1.4.0');
  const again = json('check', job, '--details').nodes.local;
  assert.equal(again.inputs.books.version, '1.4.0');
  assert.equal(json('job', id).inputs.books.version, '1.3.0');
});
