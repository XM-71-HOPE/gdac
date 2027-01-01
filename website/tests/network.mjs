import assert from 'node:assert/strict';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { network } from './loopback.mjs';

const port = Number(process.env.GDAC_NETWORK_PORT || 32870);

// Start real daemons only when explicitly requested. Both listen on loopback.
test('check and run a job on a worker, then transfer a linked dataset once', async t => {
  const { dir, home, run, gdac, json, ready, start, completed, outputCommand, hasScripts } = network(t, 'desk');
  const invite = join(dir, 'lab.invite');
  const file = join(dir, 'hello.toml');
  const job = readFileSync(new URL('../../examples/hello.toml', import.meta.url), 'utf8');
  run('desk', ['init', '--id', 'desk', '--virtual', '8GiB', '--port', String(port)]);
  await start('desk');
  run('desk', ['network', 'invite', '--id', 'lab', '--role', 'worker',
    '--port', String(port + 3), '--virtual', '16GiB', '--out', invite]);
  run('lab', ['network', 'join', invite, '--my-host', '127.0.0.1']);
  const hasSetup = /^  runtime\s/m.test(gdac('help'));
  if (hasSetup) {
    // Check the enrolled worker before it starts. Never opt the test machine into a new policy.
    const nodeDir = join(dir, 'lab/nodes/lab');
    const routed = run('desk', ['--via', 'lab', 'runtime', 'check', 'native'], 1);
    assert.match(routed.stderr, /--via|locally/);
    const checkNative = (...args) =>
      JSON.parse(run('lab', ['--json', 'runtime', 'check', 'native', ...args]).stdout);
    const first = checkNative();
    assert.equal(first.node, 'lab');
    assert.equal(first.runtimes.native.status, 'available');
    assert.equal(first.runtimes.native.backend, 'bubblewrap');
    const setup = JSON.parse(run('lab', ['--json', 'runtime', 'setup', 'native']).stdout);
    assert.equal(setup.configured, true);
    assert.equal(setup.changed, false);
    const rejected = run('lab', ['runtime', 'setup', 'native', '--allow-unix-gpu',
      'GPU-00000000-0000-0000-0000-000000000001'], 1);
    assert.match(rejected.stderr, /allow-unix-gpu/);
    assert.deepEqual(checkNative('--dir', nodeDir), first);
    assert.equal(existsSync(join(nodeDir, 'runtime-native.json')), false);
    assert.equal(existsSync(join(nodeDir, 'runtime-native-gpu.json')), false);
  }
  await start('lab');
  if (hasSetup) {
    const report = JSON.parse(run('lab', ['--json', 'runtime', 'check', '--all']).stdout);
    assert.deepEqual(Object.keys(report.runtimes).sort(), ['docker', 'native', 'venv']);
    assert.equal(report.runtimes.native.backend, 'bubblewrap');
  }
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
  assert.deepEqual(json(...outputCommand, id, result), { job_id: id, directory: result });
  assert.equal(readFileSync(join(result, 'greeting.txt'), 'utf8'), 'Hello from lab\n');

  // Changing client access leaves lab's service role intact.
  gdac('network', 'access', 'lab', 'viewer');
  assert.equal(JSON.parse(run('lab', ['--json', 'job', id]).stdout).state, 'succeeded');
  run('lab', ['logs', id], 1);
  gdac('network', 'access', 'lab', 'operator');
  assert.equal(run('lab', ['logs', id]).stdout, 'Hello from lab\n');
  gdac('network', 'access', 'lab', 'none');
  run('lab', ['jobs'], 1);

  if (hasSetup) {
    const guide = readFileSync(new URL('../src/content/docs/guides/runtime-setup.md', import.meta.url), 'utf8');
    const script = 'echo "$GDAC_NODE_ID" > outputs/node.txt';
    const args = ['--ram', '128MiB', '--', script];
    for (const command of ['check', 'submit']) {
      assert.ok(guide.includes(`gdac ${command} --ram 128MiB -- '${script}'`));
    }
    gdac('check', '--node-id', 'lab', ...args);
    assert.equal(json('jobs', '-a').length, 1);
    const probe = json('submit', '--node-id', 'lab', ...args);
    assert.equal((await completed(probe.id)).node, 'lab');
    const destination = join(dir, 'runtime-result');
    gdac(...outputCommand, probe.id, destination);
    assert.equal(readFileSync(join(destination, 'node.txt'), 'utf8'), 'lab\n');
  }

  // Working with Packages uses a link on the voter and a copy on the worker.
  const dataset = join(home, 'nodes/desk/inbox/dataset');
  const ref = 'datasets/project-a@1.3.0';
  mkdirSync(dataset, { recursive: true });
  writeFileSync(join(dataset, 'validation.txt'), 'sample-17\n');
  gdac('package', 'link', dataset, ref);
  const request = () => json('package', 'transfer', ref, '--to', 'lab');
  const transfer = request();
  assert.equal(transfer.source, 'desk');
  assert.equal(transfer.target, 'lab');
  await ready('the linked dataset to reach lab', () => {
    const current = json('package', 'list').transfers[transfer.id];
    assert.ok(!current.error, current.error);
    return current.done;
  });
  const { replicas } = json('package', 'inspect', ref).versions[ref];
  assert.equal(replicas.desk.origin, 'link');
  assert.equal(replicas.lab.origin, 'manual');
  const again = request();
  assert.equal(again.done, true);
  assert.ok(!again.error && !again.id);

  if (hasScripts) {
    // Match the guide but never execute arbitrary Markdown from the site.
    const script = `exec python3 -I -c "
import multiprocessing as mp
import os
print(mp.get_start_method(), flush=True)
with mp.Pool(1) as pool:
    child = pool.apply_async(os.getpid).get(timeout=10)
    print(os.getpid(), child)
" > outputs/pool.txt`;
    const args = ['submit', '--node-id', 'lab', '--ram', '1GiB', '--'];
    const guide = readFileSync(new URL('../src/content/docs/guides/add-a-worker.mdx', import.meta.url), 'utf8');
    assert.ok(guide.includes(`gdac_desk ${args.join(' ')} '${script}'`));
    const pool = json(...args, script);
    const job = await completed(pool.id);
    assert.equal(job.node, 'lab');
    assert.equal(job.attempts.length, 1);
    const out = join(dir, 'python-result');
    gdac(...outputCommand, pool.id, out);
    const report = readFileSync(join(out, 'pool.txt'), 'utf8');
    assert.match(report, /^(fork|spawn|forkserver)\n[1-9]\d* [1-9]\d*\n$/);
    const [, parent, child] = report.trim().split(/\s+/);
    assert.notEqual(parent, child);
  }
});
