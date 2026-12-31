import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';

// Check the selected build before deciding whether older releases can skip
// an exercise. Archives without Git metadata can use a feature profile.
export function checkProfile(hasWorkloads, hasScripts, hasBinding, version) {
  const profile = process.env.GDAC_TEST_PROFILE;
  if (!profile) return;
  const beta = profile === 'beta.1' || profile === 'development';
  assert.ok(beta || ['alpha', 'alpha.1', 'alpha.2', 'alpha.3', 'alpha.4'].includes(profile),
    'Unknown GDAC_TEST_PROFILE');
  assert.equal(hasWorkloads, beta || ['alpha.3', 'alpha.4'].includes(profile),
    'Wrong GDAC feature set for ' + profile);
  assert.equal(hasScripts, beta || profile === 'alpha.4',
    'Unexpected script support for ' + profile);
  assert.equal(hasBinding, beta, 'Unexpected GPU binding support for ' + profile);

  if (profile === 'alpha' || profile === 'development') return;
  const guide = readFileSync(new URL('../src/content/docs/installation.md', import.meta.url), 'utf8');
  const row = guide.split('\n').find(line => line.startsWith('| `v0.1.0-' + profile + '` |'));
  assert.ok(row, 'Missing installation guide entry for ' + profile);
  const { version: release, revision, modified } = version();
  assert.equal(modified, false, 'Expected a clean release build');
  if (beta || profile === 'alpha.4') assert.equal(release, 'v0.1.0-' + profile);
  // A release cannot include its own commit ID in its installation guide.
  if (beta || profile === 'alpha.3' || profile === 'alpha.4') {
    const tag = 'refs/tags/v0.1.0-' + profile;
    const expected = execFileSync('git', ['rev-parse', '--verify', tag + '^{commit}'], {
      cwd: new URL('../../', import.meta.url), encoding: 'utf8',
    }).trim();
    assert.equal(revision, expected, 'Unexpected revision for ' + profile);
    return;
  }
  const revisions = [...row.matchAll(/`([a-f0-9]{7})`/g)].map(match => match[1]);
  assert.ok(revisions.includes(revision.slice(0, 7)),
    'Unexpected revision for ' + profile + ' (' + revision + ')');
}
