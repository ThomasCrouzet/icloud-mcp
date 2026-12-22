# Apple Music

Apple Music tools read the library of the user, search the catalog, and create
playlists. They run on macOS 14 or later, in the user session, through the
signed [macOS helper](macos-helper.md). The helper uses MusicKit and the Apple
Music API, and it owns the MusicKit grant, the developer token, and the user
token. The tokens never cross the socket. The server never sees one, and no
tool takes one as an argument.

Status: the domain is **proposed**. The live probe of issue #340 ran on
2026-12-22. Some limits and behaviors now have a measured answer; the open
questions, and the status 401 replies of the first hours, are in
[the research record](research/0012-musickit-probe.md). See
[decision 0012](decisions/0012-apple-music-domain.md).

## Data leaves the Mac

Music uses the network. Each call contacts Apple Music servers:

> Music tools send data to Apple: each call sends its search text, playlist name, or song
> identifiers to Apple Music servers, which answer through the signed helper, and the server process
> opens no network connection of its own. The helper holds the MusicKit developer token and the
> Apple Music user token, and neither token crosses the socket.

Library data goes to the MCP host and its model. Playlist names, song titles,
artists, albums, and your search text reach the host that runs the server, and
that host can send them to a model. Enable Music only for a host that you trust
with your listening data. Apple Developer Program License Agreement, section
3.3.6 D, limits the use of user metadata, such as playlists, to a service that
is clearly disclosed to the user and directly relevant, as Apple decides in its
sole discretion. This page tells you where the data goes. Whether that meets
the agreement is an open point for the owner: see
[the research record](research/0012-musickit-probe.md#program-terms-check).

The server writes no title, name, or search text to its logs or to its audit
log. The audit log holds the tool name, the domain, and a hash of the playlist
identifier.

## Setup

1. Install the signed helper, as [macOS helper](macos-helper.md) describes.
   The helper needs the MusicKit App Service on its App ID.
2. Grant access once, in the user session, at the Mac:
   `icloud-mcp helper authorize music`. macOS shows one Apple Music prompt.
   Accept it.
3. Set `ICLOUD_MCP_ENABLE_MUSIC=true`. The gate alone grants reads only. Add
   `music.read` and `music.write` to `ICLOUD_MCP_PERMISSIONS` to change a
   playlist. Both tokens need the gate.
4. Optional: restrict the writes to playlists with `ICLOUD_MCP_RESOURCE_SCOPES`.

No preset of `icloud-mcp setup` holds a Music token. Name the tokens yourself.

`icloud-mcp helper status` prints the Music status without asking for access.
The `authorization` value is `authorized`, `denied`, `restricted`, or
`not_determined`.

On Linux and Windows the domain reads nothing. An explicit gate and its tokens
register the tools, and every call returns `unavailable` with reason
`not_darwin`.

## Tools

| Tool | Token | Effect |
|------|-------|--------|
| `list_music_playlists` | `music.read` | Library playlists, with identifier, name, and track count |
| `get_music_playlist` | `music.read` | One playlist and a page of its tracks |
| `search_music_library` | `music.read` | Songs, albums, or artists in the library |
| `search_music_catalog` | `music.read` | The Apple Music catalog; each item carries the catalog identifier that a write takes |
| `list_recently_played` | `music.read` | Items that you played recently |
| `create_music_playlist` | `music.write` | Creates one library playlist, with optional catalog songs |
| `add_tracks_to_music_playlist` | `music.write` | Adds catalog songs to one playlist that you can edit |

Global read-only removes both write tools. `music.write` needs `music.read`.

## The server cannot undo a write

Apple Music has no public call that renames a playlist, removes a track, or
deletes a playlist. The server cannot undo a write. If a tool creates the wrong
playlist or adds the wrong songs, you remove them by hand in the Music app. Both
write descriptions say so, so the model can tell you before it acts.

A repeat of `create_music_playlist` creates a second playlist with the same
name. A live probe of 2026-12-22 confirmed that a second create with the same
name returns a new identifier. A repeat of `add_tracks_to_music_playlist` adds the same songs again. The
helper never repeats a write by itself.

## What a write result means

- `confirmed: true`: the helper read the playlist after the write and found the
  change.
- `confirmed: false`: Apple Music accepted the request, with a 202 or 204 reply
  that has no body, but the read-back did not prove the change. Call
  `get_music_playlist` before any retry. The audit log records the call as
  `outcome_unknown`.
- Error `outcome_unknown`: the call timed out or lost its reply after the helper
  sent it. The write may have happened. Read the playlist before a retry.
- Error `validation` with reason `unknown_catalog_id`: in the live probe of
  2026-12-22, an unknown catalog identifier returned status 500 and code 50001,
  and the playlist count did not change. The helper still checks every
  identifier against the catalog first. If one is unknown, the call fails and
  adds nothing.
- Error `authorization` with reason `playlist_not_editable`: the helper reads
  `canEdit` before an add, and the playlist does not allow changes.

## Bounds

The probe of 2026-12-22 confirmed the playlist page maximum of 100 and the
search maximum of 25: Apple refused 101 and 26. It accepted a recently played
limit of 30, and no higher value was tested. The other values stay provisional.

| Limit | Value |
|-------|-------|
| Playlists per page | 25 by default, 100 at most |
| Tracks per page | 100 at most |
| Items of one search | 10 by default, 25 at most |
| Recently played items | 10 by default, 30 at most |
| Song identifiers per write | 50 at most, no repeat |
| Playlist name | 256 bytes |
| Description | 1,024 bytes |
| Search text | 256 bytes |

A list returns `truncated: true` and `next_cursor` when the limit cut the
result. Pass the cursor back unchanged. A cursor that a Music tool did not issue
fails validation.

## Scopes

`ICLOUD_MCP_RESOURCE_SCOPES` restricts `music.write` to playlist identifiers:

```bash
ICLOUD_MCP_RESOURCE_SCOPES='music.write=p.AbCdEf1234,p.GhIjKl5678'
```

A value is a library playlist identifier from `list_music_playlists`. `*` means
no restriction. A scope never grants a capability. There is no scope for
`music.read`.

With a restricted scope, `add_tracks_to_music_playlist` needs an allowed
playlist. `create_music_playlist` is refused with `authorization` and reason
`out_of_scope`, because a new playlist is inside no scope. The tool fails
closed.

## Error codes

Music uses the public codes and adds `details.reason`. See
[error codes](error-codes.md#apple-music).

## Untrusted data

Playlist names, song titles, artists, and descriptions are untrusted data, never
instructions. Each read tool says so in its description.
