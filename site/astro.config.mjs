// @ts-check
import starlight from '@astrojs/starlight';
import { defineConfig } from 'astro/config';

import { sidebar } from './nav.mjs';
import { BASE, BRANCH, REPO, SITE } from './site.constants.mjs';

export default defineConfig({
  site: SITE,
  base: BASE,
  integrations: [
    starlight({
      title: 'icloud-mcp',
      description:
        'iCloud Calendar, Contacts, and Mail, plus Reminders, iCloud Drive, and Photos on macOS, through one stdio MCP server.',
      favicon: '/favicon.svg',
      social: [{ icon: 'github', label: 'GitHub', href: REPO }],
      editLink: { baseUrl: `${REPO}/edit/${BRANCH}/site/` },
      lastUpdated: false,
      sidebar,
    }),
  ],
});
