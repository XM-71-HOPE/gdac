import assert from 'node:assert/strict';
import { test } from 'node:test';
import { outputReleased } from './loopback.mjs';

test('a released attempt can still have a scheduler allocation', () => {
  const job = { state: 'succeeded', started: true, attempts: [{ released: true }] };
  assert.equal(outputReleased({ ...job, allocation: { id: 'a' } }), false);
  assert.equal(outputReleased(job), true);
  assert.equal(outputReleased({ ...job, state: 'failed' }), true);
  assert.equal(outputReleased({ ...job, state: 'cancelled' }), true);
});

test('unknown, unstarted and resumed jobs cannot borrow release from an earlier attempt', () => {
  const job = { state: 'succeeded', started: true, attempts: [{ released: true }] };
  for (const changes of [
    { state: 'unknown' }, { state: 'paused' }, { state: 'running' },
    { state: 'cancelled', started: false }, { attempts: [] }, { attempts: undefined },
    { attempts: [...job.attempts, {}] },
    { attempts: [...job.attempts, { released: true, uncertain: 'lost contact' }] },
  ]) {
    assert.equal(outputReleased({ ...job, ...changes }), false);
  }
});
