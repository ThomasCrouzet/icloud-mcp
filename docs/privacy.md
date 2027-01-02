# Privacy policy

Effective date: 2026-12-22

This policy covers the `icloud-mcp` server, its setup command, and the macOS
helper app `IcloudMcpHelper.app`. ThomasCrouzet/icloud-mcp is an open source
project. Thomas Crouzet maintains it.

## Summary

- The maintainer receives none of your data. The project operates no server,
  has no user accounts, and has no telemetry, crash reporting, advertising, or
  analytics in the software.
- The software runs on your computer and connects to your own iCloud account.
- **Your data goes to the AI app that you connect.** That app can send it to an
  AI model that another company operates. The privacy policy of that company
  applies to it.

## Data that the software reads and changes

The software uses only the domains and permissions that you enable. It acts when
your AI app calls a tool, when you run a command, or when you enable change
notifications.

| Domain | Data |
|--------|------|
| Calendar | Calendars and events, with titles, dates, locations, map coordinates, notes, links, alarms, and recurrence. It reports that an event carries organizer or attendee metadata, and never returns the addresses |
| Contacts | Contact groups and cards, with names, organizations, phone numbers, email and postal addresses, birthdays and other dates, notes, links, social and messaging profiles, related names, and photos |
| Mail | Mailbox names, message metadata, message text, attachments, and drafts |
| Reminders | Lists and reminders, with titles, dates, notes, links, locations, alarms, and recurrence |
| iCloud Drive | File and folder names, metadata, text content, and earlier versions |
| Photos | Albums, photo and video metadata, small JPEG copies, and the small images and videos that a call imports. The latitude and longitude of an item only when you set `ICLOUD_MCP_PHOTOS_LOCATION` and a call asks for them |

Calendar reads are on by default. The default preset of the setup command also
turns on Contacts reads, and Mail reads after you confirm an iCloud Mail address.
Every change needs an explicit setting. The
[permissions and tools](agent-hosts.md#permissions-and-tools) list shows what each
permission allows.

## Where the data goes

- **Your AI app and its model.** Every tool result goes to the MCP host that
  started the server. The host can be, for example, Claude Desktop. It can send
  the result to a model provider, and it can keep a history. The software cannot
  control or delete those copies. Read the policy of your host and of its model
  provider before you enable a domain.
- **Apple.** Calendar, Contacts, and Mail requests go to fixed iCloud hosts over
  TLS. The [network allowlists](security.md#network-allowlists) name them. The
  helper app opens no Internet connection. macOS syncs the changes that the
  helper makes, and it downloads iCloud Drive items on request. macOS can also
  contact Apple to check the signature of the app.
- **People you interact with.** If you enable Mail send, a message goes to the
  recipients that the call names and that your allowlist permits. When a call
  changes or deletes an event that carries organizer or attendee metadata, iCloud
  can notify those people.

The software itself sends your data to no other destination. The maintainer does
not sell or share it, because the maintainer does not receive it.

## Data on your computer

- **Password.** The setup command stores the app-specific password in the macOS
  Keychain, in the Linux Secret Service, or in a file that only you can read. See
  [credential storage](setup.md#credential-storage).
- **Host file.** The setup command can write the configuration file of your host.
  Setup writes your Apple Account email address, the permissions, the read-only
  and domain switches, and the password source. The source includes the path of
  the password file only when setup uses a file. Setup also writes your time zone
  when it has one. With Mail, it can also write your Mail address, the Drafts
  mailbox name, and the recipients that you allow. It does not write the
  password. Setup keeps a backup of the previous file next to
  it, with all of its previous content.
- **Staged photos and videos.** `stage_photo` keeps a file in the memory of the
  server for at most 30 minutes after its last chunk. An import that runs at that
  moment ends first, and the time can stand still while the computer sleeps. To
  import a video, the helper writes it to a private temporary file, and deletes
  that file when Photos ends the import or the helper refuses it. The helper waits
  at most 30 minutes for Photos. If it stops before Photos ends the import, the
  file stays on your disk until the helper starts again. See
  [Photos](photos.md#import).
- **MCPB bundle settings.** If you install the bundle, your host stores the
  settings that you enter, with the passwords. The bundle marks the passwords as
  sensitive. The host controls how it protects them.
- **Logs.** The server writes logs and change records to stderr. They hold no
  event, contact, or message content. Your host decides how long to keep them.
- **Memory.** The server keeps some results in memory for a limited time, for
  example to answer a repeated update. A file that a tool prepares for a draft
  leaves memory 30 minutes after its last part, or when the draft is saved. A
  draft that is being saved at that moment keeps its own copy until it ends.
  The time can stand still while the computer sleeps. All of this disappears
  when the process stops.
- **Helper session token.** On macOS, the server writes a random token in a
  private temporary directory. It holds no personal data. The helper deletes the
  file when it reads the token.

## Retention

- The maintainer keeps nothing, because the maintainer receives nothing.
- The software has no database. Your data stays in iCloud until you, or a tool
  that you enabled, delete it. Drafts, files, and other items that a tool creates
  stay there too.
- iCloud Drive items that macOS downloads stay on your disk until macOS removes
  the local copy.
- The stored password, the host file, and its backups stay until you delete them.
- Your host decides how long to keep logs, bundle settings, and tool results.

## Your choices

- **Limit access.** Keep the read-only default, enable only the domains that you
  need, and use [resource scopes](agent-hosts.md#configuration-reference).
- **Withdraw access to Calendar, Contacts, and Mail.** Revoke each
  app-specific password that you created for the server at
  [appleid.apple.com](https://appleid.apple.com). Mail can use a separate one.
- **Stop photo location.** Remove `ICLOUD_MCP_PHOTOS_LOCATION`, or set it to
  `false`, and restart the server.
- **Withdraw access to Reminders, iCloud Drive, and Photos.** Remove the grant in
  System Settings, Privacy and Security.
- **Delete the stored password.** Delete the item
  `io.github.thomascrouzet.icloud-mcp` from your password store, or delete the
  password file. For the MCPB bundle, uninstall it from your host.
- **Delete the rest.** Remove the server from your host, and delete the host file
  backups. Uninstall the software and the helper app.
- **Delete the copies in your AI app.** Use the controls of that app and of its
  model provider.

## Downloads and the project site

GitHub hosts the source code, the releases, and the documentation site. Homebrew
can download a release from GitHub. Their own privacy policies apply. The project
adds no analytics to the site.

If you open an issue, its text is public. Never post credentials or personal
data.

## Changes and contact

The Git history of this page shows every change. The
[changelog](../CHANGELOG.md) names a change that affects your data.

For a question, open a [GitHub issue](https://github.com/ThomasCrouzet/icloud-mcp/issues).
For a private report, use
[private vulnerability reporting](https://github.com/ThomasCrouzet/icloud-mcp/security/advisories/new).
