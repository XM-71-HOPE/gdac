import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import linksValidator from 'starlight-links-validator';

export default defineConfig({
  site: 'https://xm-71-hope.github.io',
  base: '/gdac',
  // Also serve raw .md and .txt downloads without a trailing slash in dev.
  trailingSlash: 'ignore',
  integrations: [
    starlight({
      title: 'GDAC',
      customCss: ['./src/reading.css'],
      components: { Sidebar: './src/Sidebar.astro' },
      description: 'Schedule GPU jobs on Linux with GDAC.',
      sidebar: [
        { label: 'Overview', slug: '' },
        { label: 'Getting Started', items: ['installation', 'your-first-job'] },
        {
          label: 'The GDAC Book',
          items: [
            'book/what-is-gdac',
            'book/from-a-command-to-a-job',
            'book/thinking-in-gdac',
            'book/resources-and-placement',
            'book/priorities-and-queues',
            'book/preemption-and-recovery',
            'book/job-lifecycle',
            'book/dependencies',
            'book/packages-and-replicas',
            'book/from-preprocessing-to-training',
            'book/environments',
            'book/nodes-and-networks',
          ],
        },
        {
          label: 'Guides',
          items: [
            'guides/diagnose-a-wait',
            'guides/dashboard',
            'guides/templates',
            'guides/install-agent-skill',
            'guides/test-preemption',
            'guides/add-a-worker',
          ],
        },
        {
          label: 'Reference',
          items: ['reference/quick-reference', 'reference/commands', 'reference/job-file'],
        },
        { label: 'Automation', items: ['automation/scripts', 'automation/agents'] },
        { label: 'Development', items: ['development/testing', 'transparency', 'acknowledgments'] },
      ],
      plugins: [linksValidator()],
    }),
  ],
});
