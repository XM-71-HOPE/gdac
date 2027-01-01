import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';

test('an 8 GiB job interrupts a 12 GiB counter and the next attempt reads its step', async t => {
  const { dir, gdac, json, start, ready, completed, outputCommand } = network(t);
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '33870');
  await start();
  const counter = new URL('../../examples/counter.toml', import.meta.url);
  const hello = readFileSync(new URL('../../examples/hello.toml', import.meta.url), 'utf8');
  const file = join(dir, 'counter.toml');
  writeFileSync(file, readFileSync(counter));
  const { id } = json('submit', file);
  await ready('running', () => json('job', id).state === 'running');
  const urgent = join(dir, 'urgent.toml');
  writeFileSync(urgent, 'priority = 1\n' + hello.replace('vram = "1 GiB"', 'vram = "8 GiB"'));
  const other = json('submit', urgent);
  assert.equal((await completed(other.id)).attempts.length, 1);
  const { attempts } = await completed(id);
  assert.equal(attempts.length, 2);
  assert.equal(attempts[0].stops[0].reason, 'preempt');
  assert.equal(attempts[0].finalize, undefined);
  assert.equal(attempts[1].main.kind, 'resume');
  assert.equal(attempts[1].finalize.phase, 'exited');
  const result = join(dir, 'proof');
  gdac(...outputCommand, id, result);
  const read = file => readFileSync(join(result, file), 'utf8');
  assert.equal(read('reason'), 'preempt\n');
  assert.equal(read('history'), 'complete\n');
  assert.ok(Number(read('step')) > 0);
  assert.equal(Number(read('next')), Number(read('step')) + 1);
});

test('a failed child leaves diagnostics for on_failure and export after release', async t => {
  const { dir, gdac, json, start, completed, outputCommand } = network(t);
  gdac('init', '--virtual', '16GiB', '--port', process.env.GDAC_TEST_PORT || '33870');
  await start();
  const path = join(dir, 'diagnostics.toml');
  writeFileSync(path, `name = "diagnostics"
[requires]
ram = "1 GiB"
[requires.gpu]
vram = "1 GiB"
[commands]
start = """
set -e
cd "$GDAC_TMP"
exec /bin/sh -c '(echo step-17 > step && exit 23) & child=$!; wait "$child"'
"""
on_failure = """
set -e
test "$PWD" = "$GDAC_JOB_DIR"
cat "$GDAC_TMP/step" > outputs/last-step
echo collected >> outputs/history
"""
finalize = "echo unexpected >> outputs/history"
`);
  gdac('check', path);
  assert.deepEqual(json('jobs', '-a') ?? [], []);
  const { id } = json('submit', path);
  const job = await completed(id, 'failed');
  assert.equal(job.attempts.length, 1);
  const [attempt] = job.attempts;
  assert.equal(attempt.main.code, 23);
  assert.equal(attempt.on_failure.phase, 'exited');
  assert.equal(attempt.finalize, undefined);
  const result = join(dir, 'diagnostics');
  gdac(...outputCommand, id, result);
  assert.equal(readFileSync(join(result, 'last-step'), 'utf8'), 'step-17\n');
  assert.equal(readFileSync(join(result, 'history'), 'utf8'), 'collected\n');
});
