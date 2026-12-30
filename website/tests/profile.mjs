import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// Check the selected build before deciding whether older releases can skip
// an exercise. Archives without Git metadata can use a feature profile.
export function checkProfile(hasWorkloads, version) {
  const profile = process.env.GDAC_TEST_PROFILE;
  if (!profile) return;
  assert.ok(['alpha', 'alpha.1', 'alpha.2', 'alpha.3', 'development'].includes(profile),
    'Unknown GDAC_TEST_PROFILE');
  assert.equal(hasWorkloads, profile === 'alpha.3' || profile === 'development',
    'Wrong GDAC feature set for ' + profile);

  if (!profile.startsWith('alpha.')) return;
  const guide = readFileSync(new URL('../src/content/docs/installation.md', import.meta.url), 'utf8');
  const row = guide.split('\n').find(line => line.startsWith('| `v0.1.0-' + profile + '` |'));
  assert.ok(row, 'Missing installation guide entry for ' + profile);
  const { revision, modified } = version();
  assert.equal(modified, false, 'Expected a clean release build');
  const revisions = [...row.matchAll(/`([a-f0-9]{7})`/g)].map(match => match[1]);
  assert.ok(revisions.includes(revision.slice(0, 7)),
    'Unexpected revision for ' + profile + ' (' + revision + ')');
}
