// Check the actual files uploaded to the GitHub Pages project site.
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const site = new URL('https://xm-71-hope.github.io/gdac/');
const dist = fileURLToPath(new URL('../dist/', import.meta.url));
const read = file => readFileSync(join(dist, file), 'utf8');
const files = new Set();
for (const entry of readdirSync(dist, { recursive: true, withFileTypes: true })) {
  const path = relative(dist, join(entry.parentPath, entry.name));
  // The Pages upload action follows symlinks when it builds the archive.
  assert.ok(!entry.isSymbolicLink(), 'Unexpected link in site output: ' + path);
  if (entry.isFile()) files.add(path);
}
for (const file of ['index.html', '404.html', 'pagefind/pagefind.js', 'pagefind/pagefind-entry.json']) {
  assert.ok(files.has(file), 'Missing ' + file);
}

const pages = [];
for (const file of files) {
  if (!file.endsWith('.html')) continue;
  const html = read(file);
  for (const [, link] of html.matchAll(/\s(?:href|src)="(\/[^"]*)"/g)) {
    const { pathname } = new URL(link, site);
    assert.ok(pathname.startsWith(site.pathname), file + ' points outside /gdac/: ' + link);
    const target = pathname.slice(site.pathname.length) + (pathname.endsWith('/') ? 'index.html' : '');
    assert.ok(files.has(target), file + ' points to a missing file: ' + link);
  }
  if (file === '404.html') continue;
  const canonical = new URL(file.replace(/index\.html$/, ''), site).href;
  assert.ok(html.includes('rel="canonical" href="' + canonical + '"'), file);
  pages.push(canonical);
}

const locations = file => Array.from(read(file).matchAll(/<loc>([^<]+)<\/loc>/g), m => m[1]);
assert.deepEqual(locations('sitemap-index.xml'), [site.href + 'sitemap-0.xml']);
assert.deepEqual(locations('sitemap-0.xml').sort(), pages.sort());
