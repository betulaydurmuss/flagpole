# Flags, rules and rollouts

## A flag

```json
{
  "key": "new-checkout",
  "name": "New checkout",
  "kind": "bool",
  "variants": [
    {"name": "off", "value": false},
    {"name": "on", "value": true}
  ],
  "envs": {
    "prod": {
      "on": true,
      "off": "off",
      "rules": [
        {"id": "staff", "conditions": [{"op": "in_segment", "values": ["staff"]}], "serve": {"variant": "on"}},
        {"id": "old-apps", "conditions": [{"attr": "app_version", "op": "version_lt", "values": ["4.2"]}], "serve": {"variant": "off"}}
      ],
      "fallthrough": {"rollout": [{"variant": "on", "weight": 25000}, {"variant": "off", "weight": 75000}]}
    }
  }
}
```

- `key`: lower-case letters, digits, `.`, `_` and `-`, up to 64. It never changes.
- `kind`: `bool`, `string`, `number` or `json`; every variant's value must be one.
- `variants`: two or more, each with a name used everywhere else.
- `envs`: one configuration per environment. A new flag starts off in
  every environment it does not mention, serving its first variant.

## Deciding

For a user in an environment:

1. A flag that is archived, or off in that environment, serves its `off`
   variant.
2. Otherwise the rules are tried in order; the first whose conditions all
   hold serves.
3. If none holds, the `fallthrough` serves.

Every result says which of these happened (`off`, `archived`, `rule` with
the rule's id, `fallthrough`), so "why did this user get that?" always has
an answer.

## Conditions

A condition looks at one attribute of the user. `key` is the user's key;
anything else comes from the attributes the application passes. An
attribute that is a list matches if any of its items does, and a condition
with several values matches if any value does.

| `op` | Holds when the attribute |
|---|---|
| `is`, `in` | equals a value |
| `contains`, `starts_with`, `ends_with` | contains, starts or ends with a value |
| `matches` | matches a regular expression |
| `lt`, `lte`, `gt`, `gte` | compares as a number |
| `version_lt`, `version_gte` | compares as a version: `4.2`, `v4.2.1`, `4.2.1-beta` |
| `exists` | is present at all (no values) |
| `in_segment` | the user is in one of the named segments (no `attr`) |

`"negate": true` turns any condition around. A missing attribute never
satisfies a condition, so `negate` is the way to say "not set or not this".

## Rollouts

A rollout shares users out by weight, in thousandths of a percent, adding
up to 100000. Each user is placed by hashing the flag's key with their key
(or with the attribute named in `by`), so:

- the same user always gets the same variant;
- raising a variant's share only adds users to it: nobody who had it loses
  it, because the shares are cut in order from the same place;
- different flags spread the same users differently;
- `"by": "company"` keeps everyone of one company on the same side.

The panel's slider does this for two-variant flags: it rolls the second
variant out to a percentage of everyone the rules leave over.

## Segments

```json
{"key": "beta-testers", "included": ["u-1001", "u-1002"], "excluded": ["u-1009"],
 "rules": [[{"attr": "email", "op": "ends_with", "values": ["@partner.example"]}]]}
```

A user is in a segment if they are listed in `included`, or match every
condition of any one of its rules, and are not listed in `excluded`.
Segments may name other segments; a loop stops after eight steps.

## Changes

Every change bumps the flag's `version` and is written to the history with
who made it and a sentence for each difference:

```
prod: everyone else on 10% / off 90% -> on 25% / off 75%
prod: rule staff added (on)
staging: turned on
```

An edit carries the version it started from; if someone changed the flag
in the meantime the edit is refused rather than undoing their change.
