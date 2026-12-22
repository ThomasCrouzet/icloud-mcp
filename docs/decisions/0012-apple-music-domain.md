# 0012 Apple Music domain: playlists and catalog search

- Status: proposed. The live probe of 2026-12-22 answered Q1 and
  parts of Q2, Q3, Q4, and Q6. Q5 is not verified.
- Issue: #340. Implementation: #344.
- Scope: one helper domain, two permission tokens, five read tools, two write
  tools, one resource scope, one new network effect. No new credential.
- Decision owner: maintainers.
- Gate on merge: the branch stays out of `main` until the live test with the
  owner passes (campaign decision of 2026-12-21).

## Decision

The implementation was written against the public MusicKit interface and the
Apple Music API documentation, and tested with fakes. The live probe of
2026-12-22 used a separate signed app with the same App ID, not this helper.
[Research 0012](../research/0012-musickit-probe.md) holds the full record,
with the status 401 replies of the first hours.

| Question | Decision | Decisive evidence |
|----------|----------|-------------------|
| Q1. Signing and provisioning: authorization `authorized` after one prompt, no profile first, notarization accepted. | Go. | Verified on 2026-12-22: authorized after one prompt, Developer ID signed, notarized, without a provisioning profile. |
| Q2. Reads: library songs, albums, playlists, recently played, catalog search. | Partly verified. | The library, recently played, and catalog search reads returned data. Some requests returned status 401 in the first hours after the App ID was registered, and the cause is not proven. |
| Q3. Writes: create a playlist, add catalog songs, add a song to the library. | Playlist writes verified. The library add was not run. | Create returned 201 and add returned 204, each confirmed by a read back through `MusicDataRequest`. The SDK marks the MusicKit playlist write calls unavailable on macOS. |
| Q4. Rename, remove a track, delete a playlist. | No public path. DELETE verified; rename and remove a track not run. | The Apple Music API documents no call for these on a library playlist. DELETE on a test playlist returned 401 in both write runs. In the second write run no other request returned 401, and the playlist was still there 30 seconds later. |
| Q5. Errors: no subscription, denied, revoked. | Not verified | The code keeps one reason for each: `subscription_required`, `tcc_denied`, `tcc_restricted`, `tcc_not_determined`. |
| Q6. Network process and tokens. | Process verified; token path not verified. | The process that calls `MusicDataRequest` sent the traffic itself. The design keeps both tokens inside the helper. |

## Writes with a public path and writes without

| Write | Public path | Shipped |
|-------|-------------|---------|
| Create a library playlist, with optional catalog songs | `POST /v1/me/library/playlists` through `MusicDataRequest` | Yes, `create_music_playlist` |
| Add catalog songs to a library playlist | `POST /v1/me/library/playlists/{id}/tracks` through `MusicDataRequest` | Yes, `add_tracks_to_music_playlist` |
| Add a song to the library | `POST /v1/me/library` | No. It is not a playlist write and the issue does not ask for it. |
| Rename a playlist | None documented | No |
| Remove a track from a playlist | None documented | No |
| Delete a playlist | None documented. DELETE returned 401. | No |
| Reorder tracks | None documented | No |

A playlist cannot be deleted by API. The server cannot undo a write, so the
owner removes a mistaken playlist by hand in the Music app. Both write tools say
so in their description.

## Network boundary

The README, `docs/architecture.md`, and the threat model use this sentence:

> Music tools send data to Apple: each call sends its search text, playlist name, or song
> identifiers to Apple Music servers, which answer through the signed helper, and the server process
> opens no network connection of its own. The helper holds the MusicKit developer token and the
> Apple Music user token, and neither token crosses the socket.

Maps uses the same shape ([decision 0011](0011-maps-domain.md)). The helper no
longer has "no network connection": the README says that Music is the exception
and names it.

## Permission tokens and bounds

| Item | Decision |
|------|----------|
| Tokens | `music.read` and `music.write`. `music.write` needs `music.read`. |
| Gate | `ICLOUD_MCP_ENABLE_MUSIC`, default `false`. The gate alone grants reads. |
| Presets | None. No preset holds a Music token. See open question 2. |
| Resource scope | `ICLOUD_MCP_RESOURCE_SCOPES=music.write=<playlist id>[,...]` from the first release, because a mistaken add cannot be undone. |
| Global read-only | Removes both write tools. The reads stay. |
| Authorization | `icloud-mcp helper authorize music` asks for MusicKit access once, at the Mac. |

| Bound | Value (provisional) |
|-------|---------------------|
| Playlists per page | 25 by default, 100 at most |
| Tracks per page | 100 at most |
| Search items | 10 by default, 25 at most |
| Recently played | 10 by default, 30 at most |
| Song identifiers per write | 50 at most, no repeat |
| Playlist name | 256 bytes |
| Description | 1,024 bytes |
| Search text | 256 bytes |
| Identifier | 64 bytes, letters, digits, `.`, `_`, `-` |

The probe confirmed the maximum of 100 playlists and 25 search items. It accepted
30 recently played items and tested no higher value. The other limits come from
the SDK and the API documentation.

## Write rules

- The helper never repeats a write. A timeout after dispatch returns
  `outcome_unknown`, and the server never retries it.
- A 202 or 204 reply without a body is not a confirmation. The helper reads the
  playlist back, and the result carries `confirmed: false` when the read-back
  cannot prove the change.
- The helper checks every catalog identifier before an add. In the live probe of
  2026-12-22 an unknown identifier returned status 500 and code 50001, and the
  count did not change, so Apple did not ignore it silently in that run. An
  unknown identifier still fails the call with reason `unknown_catalog_id`, and
  nothing is added.
- The helper checks `canEdit` before an add. A playlist that the user cannot
  edit fails with reason `playlist_not_editable`.

## Open questions for the owner

1. **`create_music_playlist` under a playlist scope.** A new playlist has no
   identifier, so no playlist scope can name it. The tool fails closed: with a
   `music.write` scope other than `*`, it returns `authorization` with reason
   `out_of_scope`. The alternative is to allow the create and add the new
   identifier to the scope for the life of the process. That widens a scope that
   the operator wrote by hand, so this branch does not do it.
2. **Presets.** `assistant` and `full` hold no Music token. The tests carry one
   exemption for it. Decide which preset, if any, gets `music.read`.
3. **Program terms.** The reading in research 0012 leaves two points open:
   whether the purpose fits "access to the end user's subscription", and whether
   a model host is a disclosed service for playlist metadata.

## Re-entry conditions

Reopen this decision when one of these holds:

1. Q1 is a no-go without a profile. Then add the profile and test notarization.
   A no-go with the profile stops the domain.
2. The API gains a call to rename, remove a track from, or delete a library
   playlist. Then add the matching tool.
3. The network sample names another process than the helper. Then the boundary
   sentence names the measured process.
4. Apple changes section 3.3.6 D of the program agreement.
