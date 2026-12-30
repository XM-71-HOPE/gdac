import { execFileSync } from 'node:child_process';
import type { APIRoute } from 'astro';
import { pages } from '../../tldr';

// Keep the checkout layout so the same instructions work after extraction.
export const GET: APIRoute = () => {
  const files = pages.map(({ file }) => 'tldr/pages/linux/' + file);
  // Omit the build host's user names and local file times.
  const archive = execFileSync('tar', [
    '-czf', '-', '--numeric-owner', '--owner=0', '--group=0', '--mtime=@0',
    '-C', '..', 'tldr/README.md', ...files,
  ]);
  return new Response(new Uint8Array(archive), { headers: { 'Content-Type': 'application/gzip' } });
};
