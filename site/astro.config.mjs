// @ts-check
import starlight from '@astrojs/starlight';
import { defineConfig } from 'astro/config';

import { sidebar } from './nav.mjs';
import { BASE, BRANCH, REPO, SITE } from './site.constants.mjs';

// The sync step copies docs/assets/ to public/docs-files/assets/.
const SOCIAL_IMAGE = `${SITE}${BASE}/docs-files/assets/brand/social-preview.png`;
const SOCIAL_IMAGE_ALT =
  'icloud-mcp: iCloud MCP server for AI agents. Calendar, Contacts, Mail, Reminders, iCloud Drive, and Photos.';

export default defineConfig({
  site: SITE,
  base: BASE,
  integrations: [
    starlight({
      title: 'icloud-mcp',
      description:
        'iCloud Calendar, Contacts, and Mail, plus Reminders, iCloud Drive, and Photos on macOS, through one stdio MCP server.',
      favicon: '/favicon.svg',
      head: [
        { tag: 'meta', attrs: { property: 'og:image', content: SOCIAL_IMAGE } },
        { tag: 'meta', attrs: { property: 'og:image:width', content: '1280' } },
        { tag: 'meta', attrs: { property: 'og:image:height', content: '640' } },
        { tag: 'meta', attrs: { property: 'og:image:alt', content: SOCIAL_IMAGE_ALT } },
        { tag: 'meta', attrs: { name: 'twitter:image', content: SOCIAL_IMAGE } },
        { tag: 'meta', attrs: { name: 'twitter:image:alt', content: SOCIAL_IMAGE_ALT } },
      ],
      social: [{ icon: 'github', label: 'GitHub', href: REPO }],
      editLink: { baseUrl: `${REPO}/edit/${BRANCH}/site/` },
      lastUpdated: false,
      sidebar,
    }),
  ],
});
