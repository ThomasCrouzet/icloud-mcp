# 0012 MusicKit probe

Record of the probe for issue #340. The decision it supports is
[decision 0012](../decisions/0012-apple-music-domain.md).

- Status: proposed. The probe has not run. Every live answer below is **not
  verified**.
- The probe code is outside the repository, in the campaign lane folder
  `lane-music/probe/`. It builds `IcloudMcpMusicProbe.app`, a bundle with the
  identity of the helper. The owner runs it on the maintainer Mac, in the
  logged-in session, with a Developer ID signed and notarized build.
- Test data: playlists named `icloud-mcp-test-*` that the run creates. The probe
  reads counts and status codes. It prints no name, identifier, or token of the
  real library, and `check-report.py` rejects a report that holds any other
  text.
- Sanitization: no account value, no identifier, no name. Each answer below is a
  count, a status code, or a short token.

## Desk research, not a live result

| Source | What it says | Status |
|--------|--------------|--------|
| Apple Developer Forums, thread 805461 | MusicKit is an App Service of the App ID, tied to the App ID on the server side, with no presence in the code signature. | Quoted in issue #340. Not verified on this helper. |
| Apple Developer Account Help, supported capabilities for macOS | MusicKit is absent from the list of capabilities. | Quoted in issue #340. Not verified. |
| Apple documentation, automatic token generation for the Apple Music API | MusicKit generates the developer token for an App ID with the MusicKit App Service. | Not verified for a Developer ID build outside the App Store. |
| MusicKit interface in the macOS SDK on the build Mac | `MusicLibraryRequest` and `MusicDataRequest` exist on macOS. The playlist write calls are marked unavailable on macOS. | Read from the SDK interface file. Not a live result. |

## Probe plan

The probe changes the order of the issue as the desk research comment asks:

1. No provisioning profile first. A profile is added only if question 1 fails
   without one.
2. `MusicDataRequest` for every write, because the MusicKit playlist write calls
   are unavailable on macOS.
3. One DELETE on a test playlist, to record the status code. No other DELETE.
4. The propagation delay of a created playlist, polled up to 180 seconds.
5. The process that opens the network connection, with a positive control
   (a plain `URLSession` call to a known host from the same process) so that an
   empty sample cannot pass as an answer.

## Answers

| Question | Answer | Status |
|----------|--------|--------|
| Q1. Authorization `authorized` after one prompt, without a provisioning profile. Does notarization accept it. | Not run | **not verified** |
| Q1b. If a profile is needed: does notarization accept the embedded profile. | Not run | **not verified** |
| Q2. Library songs, albums, playlists through `MusicLibraryRequest`. | Not run | **not verified** |
| Q2b. Recently played and catalog search, and the page size and the limit of each. | Not run | **not verified** |
| Q3. Create a library playlist through `MusicDataRequest`. Status code. | Not run | **not verified** |
| Q3b. Add catalog songs to a playlist. Status code. Does Apple ignore an unknown identifier without an error. | Not run | **not verified** |
| Q3c. Add one song to the library. | Not run | **not verified** |
| Q3d. Delay before a created playlist appears in a library read. | Not run | **not verified** |
| Q4. Rename a playlist. Remove a track. Delete a playlist. Status code of the one DELETE. | Not run | **not verified** |
| Q5. Error without a subscription, with authorization denied, with authorization revoked. | Not run | **not verified** |
| Q6. Which process opens the network connection. Does the user token stay inside the helper. | Not run | **not verified** |

## Program terms check

Source: Apple Developer Program License Agreement, version LYL262, dated
2026-10-29, section 3.3.6 part D, "MusicKit".
<https://developer.apple.com/support/terms/apple-developer-program-license-agreement>
(HTML page, section 3.3.6 D, read on 2026-12-21; the page names the version
LYL262 and the date October 29, 2026).

What the text says, in short:

- The application may call the MusicKit APIs only for purposes related to
  facilitating access to the end user's Apple Music subscription.
- The application must follow the Apple Music Identity Guidelines.
- The application may not require payment for, or indirectly monetize, access to
  Apple Music.
- A user may not download, upload, or modify MusicKit Content, and MusicKit
  Content cannot be synchronized with other content, unless the documentation
  allows it.
- Album art and music-related text from MusicKit may not be used apart from
  music playback or managing playlists.
- Metadata from users, such as playlists and favorites, may be used only to
  provide a service or function that is clearly disclosed to end users and
  directly relevant to the use of the application, website, or web application,
  as Apple decides in its sole discretion.

Reading of this project, by a developer and not a lawyer:

| Point | Reading | Status |
|-------|---------|--------|
| Purpose | The tools manage the playlists of the owner's own subscription. This is plausibly "access to the end user's subscription", but the text speaks of playback in most of its examples. | Open, for the owner |
| Disclosure | `docs/music.md` states where library data and search text go: to the MCP host and its model. A statement is not proof that the use is "directly relevant" or accepted by Apple. | Open, for the owner |
| Monetization | The project is free and takes no payment. | No issue seen |
| MusicKit Content | The tools return titles, artists, and album names, and they do not return artwork or audio. They do not download MusicKit Content. | No issue seen |
| Playlist metadata to a third party | A playlist name and the track titles of a user leave the Mac for the MCP host and its model. Section 3.3.6 D limits the use of user metadata to a disclosed and relevant service. Whether a model host counts as such a service is Apple's call. | Open, for the owner |
| Apple Music Identity Guidelines | Not read in this draft. A tool server shows no badge. | Open |
| Distribution | The helper ships with Developer ID, not through the App Store. The text above does not distinguish the two channels, and this draft did not find another clause. | Not verified |

This table is a desk reading. It is not legal advice and not a statement from
Apple. The decision keeps the result **not verified** until the owner reads the
current text again at the time of the live test.
