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
            {
              label: 'I. The Basics',
              items: [
                'book/what-is-gdac',
                'book/from-a-command-to-a-job',
                'book/working-with-packages',
                'book/setting-up-an-environment',
                'book/thinking-in-gdac',
              ],
            },
            {
              label: 'II. Managing Jobs',
              collapsed: true,
              items: ['book/job-lifecycle', 'book/dependencies'],
            },
            {
              label: 'III. Scheduling',
              collapsed: true,
              items: [
                'book/resources-and-placement',
                'book/priorities-and-queues',
                'book/preemption-and-recovery',
              ],
            },
            {
              label: 'IV. Data and Environments',
              collapsed: true,
              items: [
                'book/packages-and-replicas',
                'book/environments',
                'book/from-preprocessing-to-training',
              ],
            },
            {
              label: 'V. Nodes and Networks',
              collapsed: true,
              items: [
                'book/nodes-and-networks',
                'book/trust-and-access',
                'book/availability-and-recovery',
              ],
            },
            { label: 'Appendix A. The Mathematics of Preemption', slug: 'book/the-mathematics-of-preemption' },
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
            'guides/runtime-setup',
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
