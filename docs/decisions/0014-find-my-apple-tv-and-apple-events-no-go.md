# 0014 No Find My, no Apple TV, and no Apple Events automation

- Status: no-go, accepted 2026-12-09.
- Issue: none. The research is in this record.
- Scope: the whole product. No tool, no helper domain, and no new variable.
- Decision owner: maintainers.

## Decision

Do not add a Find My domain or an Apple TV domain. Do not use AppleScript or
Apple Events to reach any app, including an app with an official scripting
dictionary. The project reaches Apple data only through standard protocols
(CalDAV, CardDAV, IMAP, SMTP) on the existing iCloud hosts, and through public
macOS frameworks in the one signed helper, `IcloudMcpHelper.app`.

## Find My

| Path | Decision | Decisive reason |
|------|----------|-----------------|
| Public framework or web API | None exists | Apple publishes no framework, web API, or App Intent that reads device or item locations from Find My. |
| Find My network accessory program | Not applicable | The program lets an accessory maker have Apple locate its own product. It gives no access to the devices of an account. |
| iCloud web services, as used by community libraries such as `pyicloud` | No-go | The services are undocumented. They need the main Apple Account password and a two-factor code, not an app-specific password. Apple can change or block them at any time. A session also reaches remote lock, erase, and play sound, which is the worst case for a server that a model drives. |
| Local caches of the Find My app on the Mac | No-go | The files are a private format. Reading them is a reverse-engineered interface and would break on a macOS update. |

Home Assistant reaches Find My through `pyicloud`. Its own documentation asks
for the regular Apple Account password and warns about repeated sign-in
notifications from Apple. That path breaks two rules of this project: an
app-specific password only, and no private or reverse-engineered Apple API.

## Apple TV

| Path | Decision | Decisive reason |
|------|----------|-----------------|
| Control of an Apple TV device on the network, as used by `pyatv` | No-go | The library implements reverse-engineered pairing and media protocols. It talks to a device on the local network, not to iCloud, and it can break with any tvOS update. |
| Up Next, watch history, or watchlist of the TV app | None exists | Apple publishes no API that reads this data. `VideoSubscriberAccount` and the TV app partner integration let a video provider send its own content to the TV app. They read nothing from the user. |
| TV.app scripting dictionary on the Mac | No-go | It is Apple Events automation. See the next section. It also covers only the local library, not Up Next. |

## Apple Events and AppleScript

Several Mac apps publish a scripting dictionary. Music.app can rename and
delete library playlists through it, which the Apple Music API cannot do. The
project still does not use it:

- Each target app needs its own Automation privacy grant, outside the one
  helper grant model.
- A script drives a running app. The app can be absent, busy, or changed by a
  macOS update, and the result is not bounded like a framework call.
- The project describes itself as a signed helper that uses public frameworks,
  not scripting. Users and reviewers treat AppleScript as scripting, whatever
  the API status of the dictionary.

[Decision 0008](0008-apple-notes-no-go.md) already rejects the Notes.app
dictionary. This record extends the rule to every app.

## What a re-entry needs

Reopen a part of this decision only when Apple ships a supported interface:

1. Find My: a public framework or web API that reads locations of the account's
   devices or items with a scoped grant, and an app-specific password or an
   equivalent credential that is not the main Apple Account password.
2. Apple TV: a public framework or web API that reads Up Next, watch history,
   or the watchlist of the account.
3. Apple Events: no re-entry. A capability that exists only through scripting
   stays out until Apple ships a framework for it.

Any re-entry also needs the usual work: a bounded tool surface, a permission
token per effect, a resource scope, redaction, mutation audit records, and live
evidence on test resources.

## Consequences

- The FAQ, the platform support page, the README, and the feature request
  template name Find My and Apple TV as out of scope and cite this record.
- The Apple Music proposal (#340, #344) ships only the writes that the Apple
  Music API supports: create a playlist and append tracks. It gets no rename,
  remove, or delete through Music.app.

## References

- [Home Assistant Apple iCloud integration](https://www.home-assistant.io/integrations/icloud/), two-factor authentication section, read 2026-12-09.
- Home Assistant `icloud` manifest (`pyicloud`) and `apple_tv` manifest (`pyatv`), read 2026-12-09.
- `sdef /System/Applications/TV.app` on macOS 27.2.1.
- [Decision 0008](0008-apple-notes-no-go.md).
- [Platform support](../platform-support.md).
