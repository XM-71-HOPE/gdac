import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const root = resolve(process.env.GDAC_TEST_ROOT || fileURLToPath(new URL('../../', import.meta.url)));
const cli = resolve(root, 'bin/gdac');
const GiB = 1024 ** 3;

// The Book embeds the snapshots so readers with an older archive can use stdin.
function example(name) {
  return JSON.parse(readFileSync(new URL('../../examples/' + name + '.json', import.meta.url), 'utf8'));
}

function plan(snapshot) {
  const input = JSON.stringify(snapshot);
  return JSON.parse(execFileSync(cli, ['plan', '--json', '-'], { input }));
}

test('a matching pair takes precedence over quiet cards and best fit resolves ties', () => {
  const snapshot = example('placement');
  const [train] = snapshot.queue;
  const pair = () => plan(snapshot).dispatches[0].gpus;
  assert.deepEqual(pair(), ['gpu-b', 'gpu-c']);
  assert.equal(plan(snapshot).nodes.desk.peak.ram, 32 * GiB);
  train.requires.gpu.same_model = false;
  assert.deepEqual(pair(), ['gpu-a', 'gpu-b']);
  train.prefers = {};
  assert.deepEqual(pair(), ['gpu-b', 'gpu-c']);
  train.requires.gpu.count = 1;
  assert.deepEqual(pair(), ['gpu-b']);
  snapshot.nodes[0].gpus.reverse();
  assert.deepEqual(pair(), ['gpu-b']);
});

test('the node must supply the entire requested set', () => {
  const snapshot = example('placement');
  const [train] = snapshot.queue;
  train.requires.gpu.labels = ['quiet'];
  assert.deepEqual(plan(snapshot).dispatches, []);
  delete train.requires.gpu.labels;
  train.requires.gpu.count = 'all';
  assert.deepEqual(plan(snapshot).dispatches, []);
  train.requires.gpu = { cards: ['bottom'], vram: '12 GiB' };
  assert.deepEqual(plan(snapshot).dispatches[0].gpus, ['gpu-c']);
});

test('a preferred placement can leave the second machine idle', () => {
  const nodes = ['desk', 'server'].map(id => ({
    id, ram: '64 GiB', gpus: [{ uuid: id + '-gpu', vram: '16 GiB' }],
  }));
  const requires = { ram: '8 GiB', gpu: { vram: '16 GiB', exclusive: 'gpu' } };
  const train = { id: 'train', priority: 10, prefers: { node: { id: 'desk' } }, requires };
  const evaluation = { id: 'eval', priority: 5, requires: { ...requires, node: { id: 'desk' } } };
  const placements = () => plan({ nodes, queue: [train, evaluation] }).dispatches.map(d => [d.job, d.node]);
  assert.deepEqual(placements(), [['train', 'desk']]);
  evaluation.priority = 11;
  assert.deepEqual(placements(), [['eval', 'desk'], ['train', 'server']]);
});

test('a strict queue protects host RAM on a node with two different cards', () => {
  const snapshot = example('queue');
  const initial = plan(snapshot);
  assert.deepEqual(initial.dispatches, []);
  assert.match(initial.waiting.eval, /strict queue protects host RAM/);
  assert.match(initial.waiting.train, /44 GiB/);
  snapshot.queue[1].requires.ram = '16 GiB';
  const smaller = plan(snapshot);
  assert.deepEqual(smaller.dispatches.map(d => [d.job, d.gpus]), [['eval', ['small']]]);
  assert.equal(smaller.nodes.desk.peak.ram, 32 * GiB);
  snapshot.queue[0].requires.gpu = { count: 2, vram: '10 GiB' };
  assert.deepEqual(plan(snapshot).dispatches, []);
});

test('backfill admits the original evaluation without displacing a running job', () => {
  const snapshot = example('queue');
  snapshot.nodes[0].backfill = true;
  const result = plan(snapshot);
  assert.deepEqual(result.dispatches.map(d => [d.job, d.gpus]), [['eval', ['small']]]);
  assert.equal(result.nodes.desk.peak.ram, 48 * GiB);
  assert.equal(result.nodes.desk.target.old.attempt, 'old-1');
  assert.ok(result.waiting.train);
});
