<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/wordmark-dark.svg">
    <img src="docs/assets/wordmark-light.svg" alt="flagpole" width="460">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/betulaydurmuss/flagpole/actions/workflows/ci.yml"><img src="https://github.com/betulaydurmuss/flagpole/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
  <a href="https://github.com/betulaydurmuss/flagpole/actions/workflows/codeql.yml"><img src="https://github.com/betulaydurmuss/flagpole/actions/workflows/codeql.yml/badge.svg" alt="codeql"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/go-1.25-00add8" alt="go 1.25"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT"></a>
</p>

flagpole is a feature flag server you can run yourself. Each flag has
variants (on and off, or any strings, numbers or JSON), and each
environment decides who gets which: rules on user attributes and
segments, then a percentage rollout for everyone else. Users stay in the
same bucket as a rollout grows, every answer says why it was given, and
every change is kept with who made it and what it did.

Applications ask over HTTP, or evaluate in memory with the Go client,
which follows changes as they are made.

One binary, no dependencies, flags kept in a JSON file.

![The board](docs/screenshots/board.png)

## Quick start

```sh
go install github.com/betulaydurmuss/flagpole/cmd/flagpole@latest

flagpole serve                    # the panel on http://127.0.0.1:8753/, flags in ./flagpole-data
flagpole serve -demo              # an invented shop's flags, history and traffic
```

`serve` prints an SDK key for each environment. In a Go program:

```go
c, err := client.New(ctx, "http://127.0.0.1:8753", os.Getenv("FLAGPOLE_SDK_KEY"))
if err != nil {
	return err
}
defer c.Close()

user := client.User{Key: userID, Attrs: map[string]any{"plan": plan, "app_version": version}}
if c.Bool("new-checkout", user, false) {
	// the one-page checkout
}
```

Anything else can ask over HTTP:

```sh
curl -s http://127.0.0.1:8753/sdk/v1/evaluate -H "Authorization: Bearer $FLAGPOLE_SDK_KEY" \
  -d '{"user": {"key": "u-1042", "attrs": {"plan": "pro"}}}'
```

## Deciding

```
$ flagpole eval -user u-2208 -attr plan=pro -attr email=lin@mail.example -attr app_version=4.3.1
flag                variant  value                                    why
dark-mode           on       true                                     rule paid
holiday-banner      none     ""                                       off
max-upload-mb       medium   50                                       rule pro
mobile-sync         on       true                                     rule new-app
new-checkout        on       true                                     fallthrough (bucket 13.276%)
pricing-page        control  {"layout":"monthly-first","badge":null}  fallthrough (bucket 41.186%)
recommendations-v2  off      false                                    fallthrough (bucket 78.593%)
search-ranker       v1       "bm25"                                   fallthrough (bucket 17.829%)
```

- **Rules** match on any attribute: equality, lists, text, regular
  expressions, numbers, versions (`app_version version_gte 4.2`), presence,
  and segments. Any condition can be turned around.
- **Segments** are named groups: listed users, plus anyone a rule matches,
  minus the excluded.
- **Rollouts** split by weight. A user's place comes from hashing the flag
  and their key (or another attribute: roll out by `company` to keep a
  team together), so raising a rollout from 10% to 25% keeps the first 10%.
- **Environments** each have their own switch, rules and rollout, and
  their own SDK key.

All of it is in [docs/flags.md](docs/flags.md); the SDK routes are in
[docs/sdk.md](docs/sdk.md).

## The panel

| Page | |
|---|---|
| Flags | Every flag against every environment: a switch for each, and what it serves, with the rollout as a bar |
| Flag | The rules of one environment as sentences, the rollout, a slider to roll a two-variant flag out further, what was served hour by hour, the whole flag as JSON to edit, a box to try any user, and the history |
| Segments | Who is in each group |
| History | Every change: who, when, and a sentence for each difference |
| SDK | The keys and how to use them |

![A flag](docs/screenshots/flag.png)

| | |
|---|---|
| ![History](docs/screenshots/history.png) | ![Segments](docs/screenshots/segments.png) |
| ![SDK](docs/screenshots/sdk.png) | ![Dark](docs/screenshots/dark.png) |

Write your name in the corner and the history will say it was you. It
follows the system's light or dark setting.

## Command line

```
flagpole serve [flags]
  -addr 127.0.0.1:8753        panel and SDK API
  -data flagpole-data         flags.json and audit.jsonl
  -envs dev,staging,prod      environments for a new data directory
  -token / $FLAGPOLE_TOKEN    require a token for the panel
  -listen-any                 allow an address outside loopback (then a token or -read-only is needed)
  -read-only                  show flags, change nothing
  -demo                       an invented shop's flags, kept in memory
flagpole eval [-data dir] [-env prod] -user key [-attr name=value]... [flag...]
flagpole cleanup [-data dir]   flags that no longer decide anything and can leave the code
flagpole keys [-data dir]      the SDK key of each environment
```

[examples/checkout](examples/checkout) is a small web handler that reads
flags with the Go client. How the pieces fit is in
[docs/architecture.md](docs/architecture.md).

## Running it in a container

```sh
docker compose -f deploy/docker-compose.yml up --build
```

The compose file keeps flags in a volume, requires a token, and publishes
the port on the host's loopback only.

## Security

See [SECURITY.md](SECURITY.md). In short: the panel token and the SDK keys
are separate and neither opens the other's routes, SDK keys can only read
one environment, changes need an action header and a matching version and
are all recorded, and the panel stays on loopback unless told otherwise.

## License

[MIT](LICENSE)
