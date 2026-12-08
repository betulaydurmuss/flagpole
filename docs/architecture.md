# How flagpole is put together

```
cmd/flagpole       serve, eval, cleanup, keys
client             the Go SDK
internal/flag      flags, conditions, segments; deciding for a user
internal/store     the data file, the history, evaluation counts, change events
internal/demo      an invented shop's flags, history and traffic
internal/server    the panel's API, the SDK API, the embedded page
```

## Deciding

`flag.Evaluate` is a pure function of a flag, an environment, a user and
the segments. The server, the command line and the Go client all call the
same function, so a flag cannot mean one thing in the panel's "Try it" box
and another in production.

Rollouts hash the flag's key and the user's key (or another attribute)
with SHA-256 and take the first eight bytes modulo 100000. The shares are
laid end to end from zero, so growing the first one only moves users into
it.

## Keeping

`store.Store` holds every flag, segment and environment in memory and
writes them to `flags.json` after each change, through a temporary file
and a rename. Every change also appends an entry to `audit.jsonl`: who,
what, a sentence per difference (from `store.Describe`) and the flag
before and after. Changes carry the version the editor read; a different
current version is refused.

Evaluation counts are kept per flag, environment, variant and hour for
two days, in memory. They show what is being served and which flags
nothing asks for any more.

## Serving

The panel's API sits behind the optional token, and anything that changes
a flag needs the `X-Flagpole-Action` header as well. The SDK API sits
behind SDK keys, one per environment, and can only read.

Subscribers to the store hear of every change. The panel uses that to
redraw; SDKs get a `change` event with the new version and fetch the
snapshot again.
