import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';

const port = Number(process.env.GDAC_NETWORK_PORT || 32870);

// Start real daemons only when explicitly requested. Both listen on loopback.
test('one voter, one worker, three check outcomes and one submission', async t => {
  const { dir, run, json, start, completed } = network(t, 'desk');
  const invite = join(dir, 'lab.invite');
  const file = join(dir, 'hello.toml');
  const job = readFileSync(new URL('../../examples/hello.toml', import.meta.url), 'utf8');
  run('desk', ['init', '--id', 'desk', '--virtual', '8GiB', '--port', String(port)]);
  await start('desk');
  run('desk', ['network', 'invite', '--id', 'lab', '--role', 'worker',
    '--port', String(port + 3), '--virtual', '16GiB', '--out', invite]);
  run('lab', ['network', 'join', invite, '--my-host', '127.0.0.1']);
  await start('lab');
  const report = run('lab', ['--json', 'jobs'], 1);
  assert.ok(JSON.parse(report.stderr).error.code);
  const check = ['--json', 'check', file, '--details'];
  writeFileSync(file, 'broken=true\n');
  const invalid = run('desk', check, 2);
  assert.equal(invalid.stdout, '');
  assert.ok(JSON.parse(invalid.stderr).error.code);
  const withVRAM = size => job.replace('vram = "1 GiB"', 'vram = "' + size + ' GiB"');
  writeFileSync(file, withVRAM(20));
  const failed = run('desk', check, 1);
  assert.equal(JSON.parse(failed.stdout).nodes.lab.code, 'vram');
  assert.ok(JSON.parse(failed.stderr).error.code);
  writeFileSync(file, withVRAM(12));
  const { nodes } = JSON.parse(run('desk', check).stdout);
  assert.equal(nodes.desk.result, 'blocked');
  assert.equal(nodes.desk.code, 'vram');
  assert.equal(nodes.lab.result, 'ready');
  assert.deepEqual(json('jobs', '-a') ?? [], []);
  const submit = ['--request-id', 'hello-17', 'submit', file];
  const { id } = json(...submit);
  assert.ok(id);
  await completed(id);
  assert.equal(json(...submit).id, id);
  assert.equal(json('jobs', '-a').length, 1);
  assert.equal(json('job', id).node, 'lab');
  const result = join(dir, 'result');
  json('fetch', id, result);
  assert.equal(readFileSync(join(result, 'greeting.txt'), 'utf8'), 'Hello from lab\n');
});
