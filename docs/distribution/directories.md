# MCP directory submissions

No submission was made for this list. Read the current rules again before each
submission. Prices and forms change.

Checked on 2026-10-31. The registry row was updated on 2026-11-04, again on
2026-11-08, and again on 2026-11-09. The Smithery eligibility row was rechecked
on 2026-11-08. On 2026-12-06, the registry row was updated again, and the
Glama, Smithery, MCP Market, Awesome MCP Servers, and Docker rows were
rechecked.
Ready-to-paste texts are in [listing copy](listing-copy.md).

| Directory | Submission path | Required fields | Current status |
|-----------|-----------------|-----------------|----------------|
| Official MCP Registry | Release workflow, then `mcp-publisher publish` with `server.json` | `name`, `version`, `description` (100 characters or fewer), `repository.url`, `websiteUrl`, `packages` | Active at `1.9.0` and marked latest, with three MCPB packages, checked 2026-12-06 through the registry search API. The registry description still names Calendar, Contacts, and Mail only. |
| Glama | Automatic GitHub index. Use "Claim" on the listing. | Public GitHub repository. Claim uses GitHub authentication. | Indexed. `https://glama.ai/mcp/servers/@ThomasCrouzet/icloud-mcp` returned HTTP 200 and shows the project, rechecked 2026-12-06. The score badge URL also returned HTTP 200. `glama.json` claims maintainership, and Glama builds the root `Dockerfile` to read the tool list. |
| PulseMCP | Web form at `/submit` | Name, repository, description, remote flag (when the form reopens) | Not listed. Submissions and listing changes are paused. The page says "Last updated: September 3, 2026". |
| mcp.so | Web form at `/submit` | Repository URL, name, listing type. Paid placement is optional. | Not listed. The site search returned 0 results for `icloud-mcp`. |
| mcpservers.org | Web form at `/submit` | Name, category, short description, repository or website or documentation URL, optional official registry name, remote flag, contact email | Unverified. Automated checks returned HTTP 403. No submission was made. |
| Cline MCP Marketplace | GitHub issue form in `cline/mcp-marketplace` | Repository URL, 400x400 PNG logo (`docs/assets/brand/logo-400.png`), reason for addition, proof that Cline completed setup from the README | Not listed. GitHub issue search found no exact submission. |
| MCP Market | Web form at `/submit` | GitHub repository URL, optional remote flag | Not listed. The direct server URL returned HTTP 404, rechecked 2026-12-06. |
| Awesome MCP Servers | Pull request to `punkpeye/awesome-mcp-servers` | Name linked to the repository, brief description, category, alphabetical order | Not listed. A README search on 2026-12-06 found no `ThomasCrouzet/icloud-mcp` entry. The contribution rules now need a link from the project to its Glama listing. |
| Docker MCP Registry | Pull request to `docker/mcp-registry` | `server.yaml`, category, Dockerfile or public remote endpoint, environment variables and secrets, icon | Not submitted. The root `Dockerfile` exists only so that a directory such as Glama can read the tool list with placeholder values. It is not a supported deployment path, and real use needs `icloud-mcp setup` on the host. The project has no public remote endpoint. |
| Smithery | `smithery.ai/new` or the Smithery CLI | Public HTTPS MCP URL, or an MCPB bundle for a local stdio server | Not listed. Rechecked 2026-12-06: signed MCPB bundles are published in `v1.9.0`; no submission was made. The direct server URL returned HTTP 404. |

## Notes

- Do not submit to PulseMCP while submissions are paused.
- Do not submit to Docker. The root `Dockerfile` is an introspection image
  with placeholder credentials, not a supported container deployment.
- For Smithery, use the signed MCPB bundle of the latest release.
- mcp.so and mcpservers.org offer paid placement. MCP Market offers a paid fast
  queue. Use a free path unless the maintainer approves a payment.
- Glama indexes the repository without a submission. Use the claim flow to
  control the listing.
- Record each submission date, account, and public URL outside this repository.
  Keep confirmation mail and reports in local storage.
