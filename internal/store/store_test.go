package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
)

func boolFlag(key string) *flag.Flag {
	return &flag.Flag{Key: key, Kind: flag.Bool, Variants: []flag.Variant{{Name: "off", Value: json.RawMessage("false")}, {Name: "on", Value: json.RawMessage("true")}}}
}

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, []string{"dev", "prod"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateUpdateToggle(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	envs := s.Envs()
	if len(envs) != 2 || !strings.HasPrefix(envs[1].SDKKey, "sdk-prod-") || len(envs[1].SDKKey) != len("sdk-prod-")+24 {
		t.Fatalf("%+v", envs)
	}
	if e, ok := s.EnvBySDKKey(envs[0].SDKKey); !ok || e.Key != "dev" {
		t.Fatal("sdk key lookup")
	}
	if _, ok := s.EnvBySDKKey(""); ok {
		t.Fatal("empty key matched")
	}
	f, err := s.CreateFlag(boolFlag("new-checkout"), "ada")
	if err != nil {
		t.Fatal(err)
	}
	if f.Version != 1 || f.Envs["prod"].Off != "off" || f.Envs["prod"].On {
		t.Fatalf("%+v", f.Envs["prod"])
	}
	if _, err := s.CreateFlag(boolFlag("new-checkout"), "ada"); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.CreateFlag(&flag.Flag{Key: "bad", Kind: flag.Bool}, "ada"); err == nil {
		t.Fatal("invalid flag created")
	}
	f, err = s.Toggle("new-checkout", "prod", true, "ada")
	if err != nil || !f.Envs["prod"].On || f.Version != 2 {
		t.Fatalf("toggle %v %+v", err, f)
	}
	if _, err := s.Toggle("new-checkout", "qa", true, "ada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown env: %v", err)
	}
	f, err = s.UpdateFlag("new-checkout", 2, "grace", func(f *flag.Flag) error {
		c := f.Envs["prod"]
		c.Rules = []flag.Rule{{ID: "staff", Conditions: []flag.Condition{{Attr: "email", Op: "ends_with", Values: []string{"@example.com"}}}, Serve: flag.Serve{Variant: "on"}}}
		c.Fallthrough = flag.Serve{Rollout: []flag.Weight{{Variant: "on", Weight: 10000}, {Variant: "off", Weight: 90000}}}
		return nil
	})
	if err != nil || f.Version != 3 {
		t.Fatalf("update %v", err)
	}
	if _, err := s.UpdateFlag("new-checkout", 2, "grace", func(*flag.Flag) error { return nil }); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := s.UpdateFlag("nope", 0, "grace", func(*flag.Flag) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := s.UpdateFlag("new-checkout", 0, "grace", func(f *flag.Flag) error { f.Envs["prod"].Off = "maybe"; return nil }); err == nil {
		t.Fatal("invalid update kept")
	}
	// An edit that changes nothing is not a new version.
	if same, _ := s.UpdateFlag("new-checkout", 0, "grace", func(*flag.Flag) error { return nil }); same.Version != 3 {
		t.Fatalf("no-op bumped version to %d", same.Version)
	}

	log := s.Audit("new-checkout", 0)
	if len(log) != 3 || log[0].Actor != "grace" || log[1].Action != "toggled" || log[2].Action != "created" || log[1].Env != "prod" {
		t.Fatalf("%+v", log)
	}
	want := []string{"prod: everyone else off -> on 10% / off 90%", "prod: rule staff added (on)"}
	if strings.Join(log[0].Summary, "|") != strings.Join(want, "|") {
		t.Fatalf("summary %q", log[0].Summary)
	}

	// Everything survives a restart.
	again := open(t, dir)
	g, err := again.Flag("new-checkout")
	if err != nil || g.Version != 3 || len(again.Audit("", 0)) != 3 || again.Version() != s.Version() {
		t.Fatalf("reopen %v %+v", err, g)
	}
	if again.Envs()[1].SDKKey != envs[1].SDKKey {
		t.Fatal("sdk keys changed on reopen")
	}
	if _, err := again.CreateFlag(boolFlag("second"), "ada"); err != nil {
		t.Fatal(err)
	}
	if again.Audit("", 1)[0].ID != 4 {
		t.Fatal("audit ids restarted")
	}
}

func TestSegmentsSnapshotEvaluate(t *testing.T) {
	s := open(t, "")
	seg := &flag.Segment{Key: "beta", Included: []string{"u-1"}}
	if _, err := s.PutSegment(seg, 0, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutSegment(seg, 0, "ada"); !errors.Is(err, ErrExists) {
		t.Fatalf("%v", err)
	}
	seg.Included = append(seg.Included, "u-9")
	if got, err := s.PutSegment(seg, 1, "ada"); err != nil || got.Version != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	if _, err := s.PutSegment(seg, 1, "ada"); !errors.Is(err, ErrConflict) {
		t.Fatal("stale segment")
	}
	if _, err := s.PutSegment(&flag.Segment{Key: "x", Rules: [][]flag.Condition{{{Attr: "a", Op: "near", Values: []string{"1"}}}}}, 0, "ada"); err == nil {
		t.Fatal("bad segment rule")
	}
	if _, err := s.PutSegment(&flag.Segment{Key: "Bad"}, 0, "ada"); err == nil {
		t.Fatal("bad segment key")
	}

	f := boolFlag("beta-ui")
	f.Envs = map[string]*flag.Config{
		"prod": {On: true, Off: "off", Rules: []flag.Rule{{ID: "beta", Conditions: []flag.Condition{{Op: "in_segment", Values: []string{"beta"}}}, Serve: flag.Serve{Variant: "on"}}}, Fallthrough: flag.Serve{Variant: "off"}},
	}
	if _, err := s.CreateFlag(f, "ada"); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot("prod")
	if err != nil || len(snap.Flags) != 1 || len(snap.Flags["beta-ui"].Envs) != 1 || snap.Segments["beta"] == nil || snap.Version != s.Version() {
		t.Fatalf("%v %+v", err, snap)
	}
	if _, err := s.Snapshot("qa"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown env snapshot")
	}
	now := time.Date(2026, 2, 3, 10, 30, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	res, err := s.Evaluate("prod", flag.User{Key: "u-9"}, nil)
	if err != nil || res["beta-ui"].Variant != "on" || res["beta-ui"].Rule != "beta" {
		t.Fatalf("%v %+v", err, res)
	}
	_, _ = s.Evaluate("prod", flag.User{Key: "u-2"}, []string{"beta-ui", "missing"})
	if _, err := s.Evaluate("qa", flag.User{Key: "u"}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown env evaluate")
	}
	hours := s.Usage().Hours("beta-ui", "prod", now, 3)
	if len(hours) != 3 || hours[2].Total != 2 || hours[2].Variants["on"] != 1 || hours[0].Total != 0 {
		t.Fatalf("%+v", hours)
	}
	if tot := s.Usage().Totals("beta-ui", now, 24); tot["prod"] != 2 {
		t.Fatalf("%v", tot)
	}
	if q := s.Usage().Quiet([]string{"beta-ui", "old"}, now, 24); len(q) != 1 || q[0] != "old" {
		t.Fatalf("%v", q)
	}
}

func TestSubscribe(t *testing.T) {
	s := open(t, "")
	ch, stop := s.Subscribe()
	defer stop()
	if _, err := s.CreateFlag(boolFlag("a"), "ada"); err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-ch:
		if c.Kind != "flag" || c.Key != "a" || c.Version != 1 {
			t.Fatalf("%+v", c)
		}
	case <-time.After(time.Second):
		t.Fatal("no change")
	}
	stop()
	stop()
}

func TestDescribe(t *testing.T) {
	a := boolFlag("x")
	a.Envs = map[string]*flag.Config{"prod": {Off: "off", Fallthrough: flag.Serve{Variant: "off"}, Rules: []flag.Rule{
		{ID: "one", Conditions: []flag.Condition{{Attr: "plan", Op: "is", Values: []string{"pro"}}}, Serve: flag.Serve{Variant: "on"}},
		{ID: "two", Conditions: []flag.Condition{{Attr: "country", Op: "in", Values: []string{"TR"}}}, Serve: flag.Serve{Variant: "on"}},
		{ID: "three", Conditions: []flag.Condition{{Op: "in_segment", Values: []string{"beta"}}}, Serve: flag.Serve{Variant: "on"}},
	}}}
	b := clone(a)
	b.Name, b.Tags, b.Archived = "X", []string{"ui"}, true
	b.Variants[1].Value = json.RawMessage("true ")
	b.Variants = append(b.Variants, flag.Variant{Name: "maybe", Value: json.RawMessage("false")})
	c := b.Envs["prod"]
	c.On, c.Off = true, "on"
	c.Rules = []flag.Rule{c.Rules[1], c.Rules[0]}
	c.Rules[0].Conditions[0].Negate = true
	c.Rules[1].Serve = flag.Serve{Rollout: []flag.Weight{{Variant: "on", Weight: 50000}, {Variant: "off", Weight: 50000}}, By: "org"}
	got := strings.Join(Describe(a, b), "|")
	for _, want := range []string{`renamed to "X"`, "archived", "tags now ui", "variant on now true ", "variant maybe added", "prod: turned on", "prod: off now serves on",
		"prod: rule two now matches country not in TR", "prod: rule one on -> on 50% / off 50% by org", "prod: rule three removed", "prod: rules reordered"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if d := Describe(a, a); len(d) != 0 {
		t.Errorf("%v", d)
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open("", nil); err == nil {
		t.Fatal("no environments")
	}
	if _, err := Open("", []string{"Prod"}); err == nil {
		t.Fatal("bad environment key")
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "flags.json"), []byte("{"), 0o600)
	if _, err := Open(dir, []string{"dev"}); err == nil {
		t.Fatal("broken file opened")
	}
}
