// Search titles and meta descriptions for key pages, by slug. The sync step
// applies them. A page with a title here keeps its H1 text as sidebar label.
// Keep each description between 50 and 160 ASCII characters.
const quickstart = (host) =>
  `Connect ${host} to iCloud Calendar, Contacts, and Mail with icloud-mcp: install, run setup, write the host block, and make a first read-only call.`;

export const seo = {
  quickstart: {
    title: 'iCloud MCP server quickstarts',
    description:
      'Install icloud-mcp and connect an MCP host to iCloud in about three minutes. One page each for Hermes Agent, Claude Code, Codex CLI, Claude Desktop, and more.',
  },
  'quickstart/hermes': {
    title: 'iCloud MCP server for Hermes Agent',
    description:
      'Connect Hermes Agent to iCloud Calendar, Contacts, and Mail with icloud-mcp: install, run setup, paste the config.yaml block, and make a first read-only call.',
  },
  'quickstart/claude-code': {
    title: 'iCloud MCP server for Claude Code',
    description:
      'Connect Claude Code to iCloud Calendar, Contacts, and Mail with icloud-mcp: install, run setup, write .mcp.json or use claude mcp add, and make a first call.',
  },
  'quickstart/claude-desktop': {
    title: 'iCloud MCP server for Claude Desktop',
    description: quickstart('Claude Desktop'),
  },
  'quickstart/cursor': {
    title: 'iCloud MCP server for Grok Build (formerly Cursor)',
    description:
      'Connect Grok Build (formerly Cursor) to iCloud Calendar, Contacts, and Mail with icloud-mcp: install, run setup, and make a first read-only call.',
  },
  'quickstart/vscode': {
    title: 'iCloud MCP server for VS Code',
    description: quickstart('VS Code'),
  },
  'quickstart/zed': {
    title: 'iCloud MCP server for Zed',
    description: quickstart('Zed'),
  },
  'quickstart/codex': {
    title: 'iCloud MCP server for Codex CLI',
    description: quickstart('Codex CLI'),
  },
  'quickstart/generic': {
    title: 'iCloud MCP server for any stdio MCP host',
    description: quickstart('any stdio MCP host'),
  },
  compare: {
    title: 'iCloud MCP servers compared: which one to choose',
    description:
      'Compare ThomasCrouzet/icloud-mcp with other iCloud and Apple MCP servers: transport, platforms, domains, default permissions, credentials, and signing.',
  },
  faq: {
    title: 'iCloud MCP server FAQ: Claude, Linux, Reminders, Mail',
    description:
      'Answers about ThomasCrouzet/icloud-mcp: iCloud Calendar for Claude, Reminders on a Mac, Linux servers, read-only mode, Mail send, Drive, and Photos.',
  },
  setup: {
    description:
      'Run icloud-mcp setup: check an app-specific password, store it in the macOS Keychain or Secret Service, choose a permission preset, and write the host file.',
  },
  'macos-helper': {
    description:
      'Install and authorize IcloudMcpHelper.app, the signed and notarized app that serves Reminders, iCloud Drive, and Photos to icloud-mcp on macOS 14 or later.',
  },
  reminders: {
    title: 'Apple Reminders MCP tools',
    description:
      'Read and change Apple Reminders from an MCP host on macOS 14 or later. icloud-mcp uses EventKit through a signed helper app, with one permission per effect.',
  },
  drive: {
    title: 'iCloud Drive MCP tools',
    description:
      'Read and change files in the iCloud Drive folder from an MCP host on macOS 14 or later, through a signed helper app, with path limits and conflict rules.',
  },
  photos: {
    title: 'Apple Photos MCP tools',
    description:
      'Search and export the Photos library of a Mac from an MCP host, and change favorites and albums. icloud-mcp uses PhotoKit through a signed helper app.',
  },
  security: {
    description:
      'How icloud-mcp limits risk: fixed iCloud destinations, TLS 1.2 or later, secret redaction, a signed helper boundary, audit records, and read-only defaults.',
  },
};
