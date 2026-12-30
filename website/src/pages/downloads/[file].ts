import type { APIRoute } from 'astro';
import skill from '../../../../skills/gdac/SKILL.md?raw';
import hostPolicy from '../../../../skills/host-policy.md?raw';
import { pages } from '../../tldr';
import license from '../../../../LICENSE?raw';

export function getStaticPaths() {
  return [
    { params: { file: 'SKILL.md' }, props: { content: skill } },
    { params: { file: 'host-policy.md' }, props: { content: hostPolicy } },
    ...pages.map(({ file, content }) => ({ params: { file }, props: { content } })),
    { params: { file: 'LICENSE.txt' }, props: { content: license } },
  ];
}

export const GET: APIRoute = ({ props }) =>
  new Response(props.content, { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
