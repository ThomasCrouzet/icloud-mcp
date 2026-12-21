# Live smoke suite

The live smoke suite checks one real iCloud account. It runs only on a
maintainer machine, by an explicit command. It never runs in CI.

**No iCloud credential goes in this repository or in its secrets.** No GitHub
workflow runs the suite, and none may be added. The repository tests fail when
a workflow names the suite or an iCloud credential variable.

## What the suite covers

| Domain | Steps |
| --- | --- |
| Calendar | create a calendar, list it, create one event in it, read the event, search the event, delete the event, delete the calendar |
| Contacts | list the address books, create one card, read it, search it, delete it |
| Mail | create an empty mailbox, list the mailboxes, run one search inside the new mailbox, delete the mailbox |

Every resource that the suite creates has the name `icloud-mcp-test-` followed
by 8 hexadecimal characters. All steps of one run share that name.

- Calendar: the suite creates its own calendar, so no other calendar is read or
  changed. The events of that calendar go away with it.
- Contacts: iCloud has no separate collection for test cards. The suite creates
  one card in the first address book. The card name and the card UID are the
  run name. The suite deletes the card by that exact UID and by the ETag that
  the create returned. It reads no other card.
- Mail: the read path is proved on a mailbox that the suite created, so the
  search result holds no message from the account. The suite never fetches a
  message, a subject, a sender, or a body. A real message read is not covered.
  The mailbox name is the only mail value in the output.

## Cleanup

The cleanup runs after every run, also after a failed step or a panic. It uses
a fresh context with its own 90 second limit. It deletes by the run name:

- the calendar, with its events, found by the run name if the create answer was
  lost;
- the contact card, by its UID;
- the mailbox, by its name.

A resource that the cleanup cannot remove appears as a `LEFTOVER` line with its
kind and its test name. Delete that one resource by hand, by the same name.

## Run it locally

Store the app-specific password once, outside the repository, as for the server
(`icloud-mcp setup`, or a file with mode `0600` outside the repository). Then:

```bash
export ICLOUD_EMAIL='<apple id>'                    # the account, not a secret
export ICLOUD_MCP_CREDENTIAL_SOURCE=keychain        # or secret-service, or file:/absolute/path
export ICLOUD_MCP_LIVE_SMOKE=1                      # the explicit opt-in
go test -tags livesmoke -run '^TestLiveSmoke$' -count=1 -v ./cmd/icloud-mcp
```

Optional: `ICLOUD_MAIL_ADDRESS` when the IMAP login differs from the Apple ID.

The suite reads the credential at run time through the same credential source
as the server. It takes no credential from a command argument and prints none.
The suite fixes its own permissions: Calendar read, write, delete and
collections, Contacts read, write and delete, Mail read and mailbox create and
delete. It sets no send, no message change, and no other domain, whatever the
environment says.

The run fails closed, before any network access, with a message that names the
variable and never a value, when:

- `ICLOUD_MCP_LIVE_SMOKE` is not `1`;
- `CI` or `GITHUB_ACTIONS` is set, with any value;
- `ICLOUD_EMAIL` or `ICLOUD_MCP_CREDENTIAL_SOURCE` is missing;
- `ICLOUD_PASSWORD` or `ICLOUD_MAIL_PASSWORD` is set. Unset them and use the
  credential source.

Without the `livesmoke` build tag, the test is not compiled. `go test ./...`
never runs it.

## Read the result

A passing run prints one `PASS` line per step, one `PASS cleanup` line per
resource, and a last line `N steps, 0 failures`. The go test exit code is 0.

A failure prints `FAIL <step> (<domain> code=<code> http=<status>)`. The code is
the stable error code of the domain client. The suite prints no error message,
because a message can carry a path, an address, or an identifier. The output
holds no account value, so the log is safe to paste into an issue. Check it
before you paste it.

## Test the suite without an account

The suite logic runs against the in-process fake servers in
`internal/mcptools/live_smoke_fake_test.go`. These tests run in `make test`:

```bash
go test -race ./internal/livesmoke ./internal/mcptools -run 'TestLiveSmoke|TestPreflight|TestNoWorkflow'
```

They prove the steps, the cleanup after a failed step, the leftover report, and
that the report carries no fixture value. They do not prove how iCloud answers.
Only a live run proves that. A live run does not change the
[compatibility matrix](compatibility-matrix.md) without maintainer review.
