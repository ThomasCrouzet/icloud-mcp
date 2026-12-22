# 0012 No Apple Music domain

- Status: no-go, accepted 2026-12-22.
- Issues: #340 (probe) and #344 (implementation).
- Scope: the whole product. No tool, no helper domain, and no new variable.
- Decision owner: maintainers.

## Decision

Do not ship an Apple Music domain. A domain with five read tools and two playlist
write tools was built on a branch and tested with fakes. A separate signed probe
app tested the MusicKit calls on a real account. The domain was never merged and
never released. The reason is the license terms, not the code.

## Reason

The Apple Developer Program License Agreement, version of 2026-10-29, applies to
the signed helper. Section 3.3.6 D sets the MusicKit rules.

| Term | Effect on an MCP server |
|------|-------------------------|
| "Metadata from users (such as playlists and favorites) may be used only to provide a service or function that is clearly disclosed to end users and that is directly relevant to the use of Your Application, website, or web application, as determined in Apple's sole discretion" | Each read tool gives library data to the MCP host, and the host usually sends it to an AI model of another company. The terms do not forbid this and do not permit it. Apple alone decides. |
| "album art and music-related text from the MusicKit API may not be used separately from music playback or managing playlists" | Catalog search and recently played items return titles and artist names as text. This use can be outside playback and playlist management. |

Clear documentation and an opt-in setting reduce this risk. They do not remove it,
because the decision belongs to Apple.

Section 5.4 lets Apple revoke certificates in its sole discretion. The same
Developer ID signs the helper for Reminders, iCloud Drive, and Photos. A
revocation would put these domains at risk too. The project does not take that
risk for an optional domain.

This is the reading of the maintainers, not legal advice. Apple did not comment on
this project.

## What a re-entry needs

Reopen this decision only when Apple publishes terms or documentation that permit
an app to give the library data of a user, with the consent of that user, to an AI
model.

## References

- [Apple Developer Program License Agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/), read 2026-12-22.
- [Decision 0011](0011-maps-domain.md), the removal of the Maps domain.
