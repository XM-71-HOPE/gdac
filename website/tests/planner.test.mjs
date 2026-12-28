import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const cwd = resolve(process.env.GDAC_TEST_ROOT || fileURLToPath(new URL('../../', import.meta.url)));
const chapter = readFileSync(new URL('../src/content/docs/book/preemption-and-recovery.md', import.meta.url), 'utf8');
const GiB = 1024 ** 3;

// Run only known commands. Never pass arbitrary Markdown through a shell.
function plan(file, edit) {
  const path = `examples/${file}.json`;
  const line = edit ? `sed '${edit}' ${path} | gdac plan -` : `gdac plan ${path}`;
  assert.ok(chapter.split('\n').includes(line), `Missing exercise: ${line}`);
  const input = edit ? execFileSync('sed', [edit, path], { cwd }) : undefined;
  return JSON.parse(execFileSync('./bin/gdac', ['plan', '--json', edit ? '-' : path], { cwd, input }));
}

test('4 GiB fits alongside recovery, leaving no room for render', () => {
  const result = plan('recovery');
  assert.deepEqual(result.dispatches.map(d => [d.job, !!d.resume]), [
    ['inference', false], ['training', true],
  ]);
  assert.ok(result.waiting.render);
  assert.equal(result.nodes.home.peak.vram['gpu-0'], 16 * GiB);
});

test('5 GiB delays inference and strict queueing holds render', () => {
  const result = plan('recovery', 's/"vram": "4 GiB"/"vram": "5 GiB"/');
  assert.deepEqual(result.dispatches.map(d => d.job), ['training']);
  assert.equal(result.dispatches[0].resume, true);
  assert.match(result.waiting.inference, /17 GiB/);
  assert.equal(result.nodes.home.peak.vram['gpu-0'], 12 * GiB);
  assert.match(result.waiting.render, /strict queue/);
});

test('priority 6 allows both new waits with a peak of 14 GiB', () => {
  const result = plan('nested');
  const [render] = result.dispatches;
  assert.equal(render.job, 'render');
  assert.deepEqual(render.interrupts, { inference: 'inference-1' });
  assert.deepEqual(render.new_waits, ['inference', 'training']);
  assert.equal(result.nodes.home.peak.vram['gpu-0'], 14 * GiB);
});

test('priority 5 ties training, so inference keeps running', () => {
  const result = plan('nested', 's/"priority": 6/"priority": 5/');
  assert.deepEqual(result.dispatches, []);
  assert.ok(result.waiting.render);
  assert.equal(result.nodes.home.target.inference.attempt, 'inference-1');
});

// Each row describes one allocation in a diagram. An empty wait list means
// it has a running attempt. An absent allocation has already been released.
function snapshot(rows, budget = 16) {
  const allocations = {};
  for (const [id, vram, ram, ...waits] of rows) {
    allocations[id] = {
      ram: ram + ' GiB',
      vram: { 'gpu-0': vram + ' GiB' },
      ...(waits.length ? { waits_for: waits } : { attempt: id + '-1' }),
    };
  }
  const node = {
    id: 'home', concurrent: true, ram: '64 GiB', allocations,
    gpus: [{ uuid: 'gpu-0', vram: budget + ' GiB' }],
  };
  const input = JSON.stringify({ nodes: [node], queue: [] });
  const result = JSON.parse(execFileSync('./bin/gdac', ['plan', '--json', '-'], { cwd, input }));
  assert.ok(!result.nodes.home.blocked, result.nodes.home.blocked);
  return result;
}

test('A cannot skip B even though A and C would fit together', () => {
  const result = snapshot([['A', 12, 8, 'B'], ['B', 14, 8, 'C'], ['C', 4, 8]]);
  assert.deepEqual(result.dispatches, []);
  assert.equal(result.nodes.home.peak.vram['gpu-0'], 14 * GiB);
});

test('the heaviest GPU group is B and C, while D alone sets the RAM peak', () => {
  const result = snapshot([
    ['A', 12, 24, 'B', 'C'], ['B', 8, 8, 'D'], ['C', 8, 8, 'D'], ['D', 14, 32],
  ]);
  assert.deepEqual(result.dispatches, []);
  assert.equal(result.nodes.home.peak.vram['gpu-0'], 16 * GiB);
  assert.equal(result.nodes.home.peak.ram, 32 * GiB);
});

test('after B leaves, A can rejoin C as soon as D releases 4 GiB', () => {
  const rows = [['A', 12, 8, 'C'], ['C', 1, 8]];
  const before = snapshot([...rows, ['D', 4, 8]]);
  assert.deepEqual(before.dispatches, []);
  assert.deepEqual(before.nodes.home.target.A.waits_for, ['C']);
  assert.equal(before.nodes.home.peak.vram['gpu-0'], 16 * GiB);
  const after = snapshot(rows);
  assert.deepEqual(after.dispatches.map(d => [d.job, d.resume]), [['A', true]]);
  assert.equal(after.nodes.home.target.C.attempt, 'C-1');
  assert.equal(after.nodes.home.peak.vram['gpu-0'], 13 * GiB);
});

test('a 1 GiB middle job cannot limit reuse between two 12 GiB jobs', () => {
  const result = snapshot([['A', 12, 8, 'B'], ['B', 1, 8, 'C'], ['C', 12, 8]], 12);
  assert.equal(result.nodes.home.peak.vram['gpu-0'], 12 * GiB);
});
