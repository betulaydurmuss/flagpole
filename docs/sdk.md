# For SDKs

Every environment has an SDK key (`flagpole keys`, or the SDK page). It
reads and evaluates that environment's flags and nothing else; it cannot
change anything, and the panel's token does not work in its place.

All routes take the key as `Authorization: Bearer <key>`.

## Evaluate on the server

```
POST /sdk/v1/evaluate
{"user": {"key": "u-1042", "attrs": {"plan": "pro"}}, "flags": ["new-checkout"]}
```

Leave out `flags` for every flag that is not archived. The answer maps
each flag to its result:

```json
{"new-checkout": {"flag": "new-checkout", "variant": "on", "value": true,
  "reason": "fallthrough", "bucket": 13276, "version": 7}}
```

These evaluations are counted for the panel.

## Evaluate in the application

```
GET /sdk/v1/snapshot          every flag and segment of the environment
GET /sdk/v1/stream            server-sent events: "change" with the new version
POST /sdk/v1/usage            {"counts": {"new-checkout": {"on": 120, "off": 380}}}
```

The snapshot carries an `ETag`; send it back as `If-None-Match` to get
`304 Not Modified` when nothing changed. The stream opens with a `hello`
event that carries the current version, so a change made while
connecting is not missed; fetch the snapshot again whenever a version is
newer than the one in hand.

The Go client in [`client`](../client) does all of this:

```go
c, err := client.New(ctx, "http://127.0.0.1:8753", os.Getenv("FLAGPOLE_SDK_KEY"))
if err != nil {
	return err
}
defer c.Close() // sends the last counts

user := client.User{Key: userID, Attrs: map[string]any{"plan": plan}}
if c.Bool("new-checkout", user, false) { ... }
limit := c.Number("max-upload-mb", user, 10)
var layout struct{ Layout string }
c.JSON("pricing-page", user, &layout)
```

Answers come from memory, so asking costs nothing. An unknown flag, or a
value of the wrong type, gives the default. Counts are reported every 30
seconds.
