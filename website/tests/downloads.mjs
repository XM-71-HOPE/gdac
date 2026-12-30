// Run after the static build. The downloadable copies should always match the
// maintained files, even when an example is tested against a release archive.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
const read = path => readFileSync(new URL(path, import.meta.url), 'utf8');
for (const [file, source] of [
  ['SKILL.md', 'skills/gdac/SKILL.md'],
  ['host-policy.md', 'skills/host-policy.md'],
  ['gdac.md', 'tldr/pages/linux/gdac.md'],
  ['LICENSE.txt', 'LICENSE'],
]) {
  assert.equal(read('../dist/downloads/' + file), read('../../' + source), file);
}
const examples = read('../../tldr/pages/linux/gdac.md').match(/^`gdac .+`$/gm);
const html = read('../dist/reference/quick-reference/index.html');
assert.ok(examples?.length);
for (const example of examples) {
  const command = example.slice(1, -1).replace('{{[-a|--all]}}', '--all').replace(/[{}]/g, '');
  assert.ok(html.includes('<code>' + command + '</code>'), command);
}
