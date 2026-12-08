package client

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
	"github.com/betulaydurmuss/flagpole/internal/server"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

func TestClient(t *testing.T) {
	st, err := store.Open("", []string{"prod"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(key, kind string, a, b string) {
		f := &flag.Flag{Key: key, Kind: kind, Variants: []flag.Variant{{Name: "a", Value: json.RawMessage(a)}, {Name: "b", Value: json.RawMessage(b)}}}
		if _, err := st.CreateFlag(f, "test"); err != nil {
			t.Fatal(err)
		}
	}
	mk("dark-mode", flag.Bool, "false", "true")
	mk("banner", flag.String, `"hello"`, `"sale"`)
	mk("max-upload", flag.Number, "10", "50")
	mk("pricing", flag.JSON, `{"plan":"basic"}`, `{"plan":"pro"}`)
	srv := httptest.NewServer(server.New(server.Options{Store: st, Heartbeat: 50 * time.Millisecond}))
	defer srv.Close()

	ctx := context.Background()
	if _, err := New(ctx, srv.URL, "wrong"); err == nil {
		t.Fatal("wrong key accepted")
	}
	c, err := New(ctx, srv.URL, st.Envs()[0].SDKKey, Options{Report: -1, Retry: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	u := User{Key: "u-1"}
	if c.Bool("dark-mode", u, true) || c.String("banner", u, "") != "hello" || c.Number("max-upload", u, 0) != 10 {
		t.Fatal("first values")
	}
	var p struct{ Plan string }
	if !c.JSON("pricing", u, &p) || p.Plan != "basic" {
		t.Fatalf("json %+v", p)
	}
	if !c.Bool("missing", u, true) || c.String("missing", u, "def") != "def" || c.JSON("missing", u, &p) {
		t.Fatal("defaults for an unknown flag")
	}
	if c.String("dark-mode", u, "def") != "def" {
		t.Fatal("wrong type should give the default")
	}
	if r := c.Evaluate("missing", u); r.Reason != "unknown_flag" {
		t.Fatalf("%+v", r)
	}

	// A change on the server reaches the client over the stream.
	if _, err := st.UpdateFlag("dark-mode", 0, "test", func(f *flag.Flag) error {
		f.Envs["prod"].On = true
		f.Envs["prod"].Fallthrough = flag.Serve{Variant: "b"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !c.Bool("dark-mode", u, false) {
		if time.Now().After(deadline) {
			t.Fatal("change never arrived")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if c.Version() != st.Version() {
		t.Fatalf("version %d, store %d", c.Version(), st.Version())
	}
	c.Close()
	// Close reports what was counted.
	if tot := st.Usage().Totals("dark-mode", time.Now(), 1); tot["prod"] < 2 {
		t.Fatalf("usage not reported: %v", tot)
	}
}
