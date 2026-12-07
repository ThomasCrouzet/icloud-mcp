## Summary

Describe the change and the problem that it solves.

## Scope

State the affected domain and capability gate. Name any protocol change.

## Checks

- [ ] `make check` (gofmt, vet, docs, guards, race tests, coverage floors)
- [ ] `make lint`
- [ ] `make check-release-metadata` when the change sets a version in `server.json`
      or adds a `CHANGELOG.md` section
- [ ] `make check-registry` only for a release pull request, after publication
- [ ] `make protocol-evidence EVIDENCE_DIR=/absolute/path/outside/repository`
      when the change touches a protocol path. Keep the evidence local.
- [ ] `CHANGELOG.md` and the applicable document under `docs/` are updated.

## Safety

- [ ] No secret, app-specific password, token, certificate, or live account data is included.
- [ ] The change keeps the fixed egress allowlists and the per-domain client boundaries.
- [ ] The change keeps global read-only precedence and independent capability gates.
- [ ] The change adds no telemetry or private Apple API, and no `os/exec` or disk write outside the exceptions that CONTRIBUTING.md lists.
