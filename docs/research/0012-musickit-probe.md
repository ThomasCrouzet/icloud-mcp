# 0012 MusicKit probe

Record of the probe for issue #340. The decision it supports is
[decision 0012](../decisions/0012-apple-music-domain.md).

- Status: proposed. The probe ran on the maintainer Mac on 2026-12-22. Some
  questions below now have a live answer. Every row that the facts do not
  answer keeps **not verified**. The status 401 replies of the first hours are
  recorded below the answers.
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
| Q1. Authorization `authorized` after one prompt, without a provisioning profile. Does notarization accept it. | `authorized` after one prompt. The build is Developer ID signed, notarized, stapled, and has no embedded provisioning profile. Gatekeeper accepted it. | Verified on 2026-12-22 |
| Q1b. If a profile is needed: does notarization accept the embedded profile. | Not needed: authorization worked without a profile. Acceptance of an embedded profile was not measured. | **not verified** |
| Q2. Library songs, albums, playlists through `MusicLibraryRequest`. | Library reads work through `MusicLibraryRequest`. Songs, albums, artists, and playlists returned pages. Page requests of 1, 100, 1,000, and 5,000 items and an offset read succeeded. The track page limit was not measured. | Verified for library reads; track limit **not verified** |
| Q2b. Recently played and catalog search, and the page size and the limit of each. | Catalog search accepts a limit of 25 and refuses 26 with `MusicDataRequest.Error` code 1. The REST playlist list accepts 100 and refuses 101 with status 400 and code 40005. Recently played over REST accepted a limit of 30. Bounds of the other reads and of `MusicLibraryRequest` recently played stay unmeasured. | Partly verified; rest **not verified** |
| Q3. Create a library playlist through `MusicDataRequest`. Status code. | Status 201 with a body that holds an identifier that starts with `p.`. | Verified on 2026-12-22 |
| Q3b. Add catalog songs to a playlist. Status code. Does Apple ignore an unknown identifier without an error. | Status 204 without a body, confirmed by read back. A duplicate add is accepted and the count becomes 3. Create with tracks returned 201 and read back confirmed it. A second create with the same name returned a new identifier. An unknown catalog identifier in an add returned status 500 and code 50001, and the playlist count did not change. Both write runs gave the same result, so Apple did not ignore it silently. An add with the wrong type returned 204; its effect was not measured. | Verified; wrong-type effect **not verified** |
| Q3c. Add one song to the library. | Not run. | **not verified** |
| Q3d. Delay before a created playlist appears in a library read. | REST showed the new playlist after 0.5 s in one run and 0.3 s in the other. `MusicLibraryRequest` did not show it within the poll of the probe in either run. | Verified for REST; the `MusicLibraryRequest` delay stays **not verified** |
| Q4. Rename a playlist. Remove a track. Delete a playlist. Status code of the one DELETE. | Rename and remove track were not run, because Apple documents no call for them. DELETE returned status 401 in both write runs. In the second run it was the only request that got 401, and the playlist still read 200 after 3 s and after 30 s. This request does not delete a playlist. | Verified for DELETE on 2026-12-22; rename and remove track **not verified** |
| Q5. Error without a subscription, with authorization denied, with authorization revoked. | Not run. The account used by the probe had a subscription. Denied and revoked states were not measured. | **not verified** |
| Q6. Which process opens the network connection. Does the user token stay inside the helper. | The probe process itself sent the bytes of the `MusicDataRequest` calls and of the catalog search. It sent none when idle and none for a library read through `MusicLibraryRequest`. The positive control, a plain `URLSession` call, was counted in the same process. The probe code sets no token header and reads no token. The path of the user token inside MusicKit was not observed. | Verified for the process; the token path **not verified** |

## Status 401 in the first hours

The first full run failed on every online request before the request was sent,
minutes after the App ID was registered. For some time after that, requests that
pass at other times returned status 401. The table counts the direct REST reads
of each read-only run, 8 per run. It leaves out the request for 101 playlists,
which Apple refuses with status 400. Times are in UTC.

| Read-only runs on 2026-12-22 | Status 401 |
|------------------------------|------------|
| One run at 14:41 | 0 of 8 |
| One run at 14:51 | 4 of 8 |
| Four runs from 15:52 to 15:58 | 1 of 32 |
| Three runs from 17:59 to 18:02 | 0 of 24 |

The first write run, at 14:41, also got 401 on 2 of these 8 reads. The second
write run started at 18:03. Only its DELETE returned 401.

The decrease fits a new App ID that becomes known to the Apple servers over some
hours. The cause is not proven. The helper reports a 401 as an error and does not
retry: a retry of a write can create a duplicate.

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
