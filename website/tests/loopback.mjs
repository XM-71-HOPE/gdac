import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { checkProfile } from './profile.mjs';

const root = resolve(process.env.GDAC_TEST_ROOT || fileURLToPath(new URL('../../', import.meta.url)));

// Local release and removal of the scheduler's allocation can arrive in
// separate reports. Use only the last attempt, even after a resume.
export function outputReleased(job) {
  const last = job.attempts?.at(-1);
  return ['succeeded', 'failed', 'cancelled'].includes(job.state) &&
    job.started === true && last?.released === true && !last.uncertain && job.allocation == null;
}

// Only the opt-in suites use this. Start each daemon with its own deployment.
export function network(t, admin = 'local') {
  const dir = mkdtempSync(join(tmpdir(), 'gdac-docs-'));
  const started = [];
  function run(node, args, expected = 0) {
    const env = { ...process.env, GDAC_ROOT: join(dir, node) };
    delete env.GDAC_HOME;
    delete env.GDAC_NODE_DIR;
    const result = spawnSync(join(root, 'bin/gdac'), args, {
      env, cwd: dir, encoding: 'utf8', timeout: 20000,
    });
    assert.ifError(result.error);
    assert.equal(result.status, expected, args.join(' ') + '\n' + result.stderr);
    return result;
  }
  const gdac = (...args) => run(admin, args).stdout;
  const json = (...args) => JSON.parse(gdac('--json', ...args));
  t.after(() => {
    const errors = [];
    for (const node of started.reverse()) {
      try { run(node, ['stop']); } catch (err) { errors.push(err); }
    }
    if (errors.length) throw new AggregateError(errors, 'Could not stop demo in ' + dir);
    rmSync(dir, { recursive: true, force: true });
  });
  async function ready(description, probe) {
    const until = Date.now() + 30000;
    while (Date.now() < until) {
      const value = probe();
      if (value) return value;
      await sleep(250);
    }
    assert.fail('Timed out waiting for ' + description);
  }
  async function start(node = admin) {
    run(node, ['start']);
    started.push(node);
    await ready(node, () => {
      const report = json('status').health[node];
      return report?.presence === 'online' && report.readiness === 'ready';
    });
  }
  const completed = (id, expected = 'succeeded') => ready(expected + ' and release for ' + id, () => {
    const job = json('job', id);
    if (['succeeded', 'failed', 'cancelled'].includes(job.state)) {
      assert.equal(job.state, expected, JSON.stringify(job));
    }
    return outputReleased(job) && job;
  });
  // Alpha 1 and 2 only support whole-job copies through fetch.
  const hasExport = /^  export\s/m.test(gdac('help', 'job'));
  const submitHelp = gdac('help', 'submit');
  const hasScripts = submitHelp.includes('--gpu-cards');
  const hasBinding = submitHelp.includes('--gpu-same-as');
  checkProfile(hasExport, hasScripts, hasBinding, () => json('--version'));
  const outputCommand = hasExport ? ['job', 'export'] : ['fetch'];
  return { dir, home: join(dir, admin), run, gdac, json, ready, start, completed, outputCommand, hasScripts, hasBinding };
}
