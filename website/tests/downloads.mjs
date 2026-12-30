// Run after the static build. The downloadable copies should always match the
// maintained files, even when an example is tested against a release archive.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
const read = path => readFileSync(new URL(path, import.meta.url), 'utf8');
for (const [file, source] of [
  ['SKILL.md', 'skills/gdac/SKILL.md'],
  ['host-policy.md', 'skills/host-policy.md'],
  ['LICENSE.txt', 'LICENSE'],
]) {
  assert.equal(read('../dist/downloads/' + file), read('../../' + source), file);
}

const directory = new URL('../../tldr/pages/linux/', import.meta.url);
const files = readdirSync(directory).filter(file => file.endsWith('.md'));
assert.ok(files.includes('gdac.md'));
const archive = fileURLToPath(new URL('../dist/downloads/gdac-tldr.tar.gz', import.meta.url));
const members = execFileSync('tar', ['-tzf', archive], { encoding: 'utf8' }).trim().split('\n');
assert.deepEqual(members.sort(), ['tldr/README.md', ...files.map(f => 'tldr/pages/linux/' + f)].sort());
for (const path of members) {
  assert.equal(execFileSync('tar', ['-xOzf', archive, path], { encoding: 'utf8' }), read('../../' + path), path);
}

const html = read('../dist/reference/quick-reference/index.html');
for (const file of files) {
  const source = readFileSync(new URL(file, directory), 'utf8');
  assert.equal(read('../dist/downloads/' + file), source, file);
  const title = source.split('\n', 1)[0];
  assert.match(title, /^# gdac( [a-z-]+)?$/);
  assert.equal(title.slice(2).replaceAll(' ', '-') + '.md', file);
  const blocks = source.trimEnd().split('\n\n');
  assert.match(blocks[1], /^> .+(\n> .+)*$/);
  const examples = [];
  for (let i = 2; i < blocks.length; i += 2) {
    assert.match(blocks[i], /^- .+:$/, file);
    assert.match(blocks[i + 1], /^`gdac .+`$/, file);
    examples.push(blocks[i + 1].slice(1, -1)
      .replace('{{[-a|--all]}}', '--all').replace('{{[-s|--short]}}', '--short').replace(/[{}]/g, ''));
  }
  assert.ok(examples.length >= 1 && examples.length <= 8, file);
  const sections = html.split('</details>').filter(s => s.includes('download="' + file + '"'));
  assert.equal(sections.length, 1, file);
  const commands = Array.from(sections[0].matchAll(/<dd[^>]*><code[^>]*>(.*?)<\/code>/g),
    m => m[1].replaceAll('&lt;', '<').replaceAll('&gt;', '>').replaceAll('&#39;', "'")
      .replaceAll('&quot;', '"').replaceAll('&amp;', '&'));
  assert.deepEqual(commands, examples, file);
}
