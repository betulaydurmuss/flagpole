# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub's
[security advisories](https://github.com/betulaydurmuss/flagpole/security/advisories/new)
rather than a public issue.

## Two kinds of key

- **The panel token** (`-token` or `$FLAGPOLE_TOKEN`) opens the panel and
  its API, which can change what every user sees. Without one, the panel
  must stay on loopback: an address outside it needs `-listen-any`, and
  then a token too unless the panel is `-read-only`.
- **SDK keys**, one per environment, open only the SDK routes of that
  environment: read the flags, evaluate them, report counts. They cannot
  change anything, see other environments or open the panel, and the panel
  token does not open the SDK routes. They are meant to live in server-side
  applications; treat them as secrets all the same.

Both are compared in constant time. `/healthz` is the only open route.

## Changes

- Every request that changes something needs the `X-Flagpole-Action`
  header, which a page on another site cannot add to a form post, and is
  refused entirely with `-read-only`.
- Every change is recorded in `audit.jsonl` with the name the person gave,
  the time and the flag before and after. The name is not authenticated:
  anyone with the token can type any name.
- Edits carry the version they started from, so a stale editor cannot undo
  someone else's change by accident.
- `flags.json` is written through a temporary file and a rename, so a
  crash never leaves it half written.

## Input

Request bodies are capped at 1 MB and must not carry unknown fields.
Regular expressions in conditions use Go's RE2, which runs in linear time.
Segments that name each other stop after eight steps. The pages are served
under a strict content security policy with nothing inline.
