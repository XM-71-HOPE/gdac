import type { APIRoute } from 'astro';
import skill from '../../../../skills/gdac/SKILL.md?raw';
import hostPolicy from '../../../../skills/host-policy.md?raw';
import tldr from '../../../../tldr/pages/linux/gdac.md?raw';
import license from '../../../../LICENSE?raw';

export function getStaticPaths() {
  return [
    { params: { file: 'SKILL.md' }, props: { content: skill } },
    { params: { file: 'host-policy.md' }, props: { content: hostPolicy } },
    { params: { file: 'gdac.md' }, props: { content: tldr } },
    { params: { file: 'LICENSE.txt' }, props: { content: license } },
  ];
}

export const GET: APIRoute = ({ props }) =>
  new Response(props.content, { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
