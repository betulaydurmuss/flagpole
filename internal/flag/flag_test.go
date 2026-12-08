package flag

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

var envs = []string{"dev", "prod"}

func checkout() *Flag {
	return &Flag{
		Key: "new-checkout", Kind: Bool, Version: 3,
		Variants: []Variant{{Name: "off", Value: json.RawMessage("false")}, {Name: "on", Value: json.RawMessage("true")}},
		Envs: map[string]*Config{
			"dev": {On: true, Off: "off", Fallthrough: Serve{Variant: "on"}},
			"prod": {On: true, Off: "off",
				Rules: []Rule{
					{ID: "staff", Conditions: []Condition{{Attr: "email", Op: "ends_with", Values: []string{"@example.com"}}}, Serve: Serve{Variant: "on"}},
					{ID: "old-apps", Conditions: []Condition{{Attr: "app", Op: "version_lt", Values: []string{"4.2"}}}, Serve: Serve{Variant: "off"}},
					{ID: "beta", Conditions: []Condition{{Op: "in_segment", Values: []string{"beta"}}}, Serve: Serve{Variant: "on"}},
				},
				Fallthrough: Serve{Rollout: []Weight{{"on", 25000}, {"off", 75000}}},
			},
		},
	}
}

var segs = map[string]*Segment{
	"beta":   {Key: "beta", Included: []string{"u-1"}, Excluded: []string{"u-2"}, Rules: [][]Condition{{{Attr: "plan", Op: "is", Values: []string{"pro"}}, {Attr: "country", Op: "in", Values: []string{"TR", "DE"}}}}},
	"loopy":  {Key: "loopy", Rules: [][]Condition{{{Op: "in_segment", Values: []string{"loopy2"}}}}},
	"loopy2": {Key: "loopy2", Rules: [][]Condition{{{Op: "in_segment", Values: []string{"loopy"}}}}},
}

func TestEvaluate(t *testing.T) {
	f := checkout()
	cases := []struct {
		name    string
		env     string
		user    User
		variant string
		reason  string
		rule    string
	}{
		{"dev", "dev", User{Key: "x"}, "on", ReasonFallthrough, ""},
		{"staff", "prod", User{Key: "x", Attrs: map[string]any{"email": "ada@example.com"}}, "on", ReasonRule, "staff"},
		{"old app", "prod", User{Key: "x", Attrs: map[string]any{"app": "4.1.9"}}, "off", ReasonRule, "old-apps"},
		{"new app falls through", "prod", User{Key: "x", Attrs: map[string]any{"app": "v4.10.0"}}, "", ReasonFallthrough, ""},
		{"listed beta", "prod", User{Key: "u-1"}, "on", ReasonRule, "beta"},
		{"beta by rule", "prod", User{Key: "z", Attrs: map[string]any{"plan": "pro", "country": "DE"}}, "on", ReasonRule, "beta"},
		{"excluded from beta", "prod", User{Key: "u-2", Attrs: map[string]any{"plan": "pro", "country": "DE"}}, "", ReasonFallthrough, ""},
		{"unknown env", "qa", User{Key: "x"}, "off", ReasonNoEnv, ""},
	}
	for _, c := range cases {
		r := Evaluate(f, c.env, c.user, segs)
		if r.Reason != c.reason || r.Rule != c.rule || (c.variant != "" && r.Variant != c.variant) {
			t.Errorf("%s: %+v", c.name, r)
		}
		if r.Version != 3 || r.Flag != "new-checkout" {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
	f.Envs["prod"].On = false
	if r := Evaluate(f, "prod", User{Key: "u-1"}, segs); r.Reason != ReasonOff || r.Variant != "off" || string(r.Value) != "false" {
		t.Errorf("off: %+v", r)
	}
	f.Envs["prod"].On = true
	f.Archived = true
	if r := Evaluate(f, "prod", User{Key: "u-1"}, segs); r.Reason != ReasonArchived {
		t.Errorf("archived: %+v", r)
	}
}

func TestRollout(t *testing.T) {
	f := checkout()
	on := 0
	const n = 20000
	for i := range n {
		r := Evaluate(f, "prod", User{Key: fmt.Sprintf("user-%d", i)}, nil)
		if r.Bucket < 0 || r.Bucket >= 100000 {
			t.Fatalf("bucket %d", r.Bucket)
		}
		if r.Variant == "on" {
			on++
		}
		// The same user always gets the same answer.
		if again := Evaluate(f, "prod", User{Key: fmt.Sprintf("user-%d", i)}, nil); again.Variant != r.Variant {
			t.Fatal("not sticky")
		}
	}
	if share := float64(on) / n; math.Abs(share-0.25) > 0.015 {
		t.Fatalf("on for %.3f of users, want 0.25", share)
	}
	// Raising the rollout only adds users: everyone who had it keeps it.
	before := map[string]bool{}
	for i := range 2000 {
		k := fmt.Sprintf("user-%d", i)
		before[k] = Evaluate(f, "prod", User{Key: k}, nil).Variant == "on"
	}
	f.Envs["prod"].Fallthrough.Rollout = []Weight{{"on", 60000}, {"off", 40000}}
	for k, had := range before {
		if had && Evaluate(f, "prod", User{Key: k}, nil).Variant != "on" {
			t.Fatalf("%s lost the feature when the rollout grew", k)
		}
	}
	// Bucketing by another attribute keeps a whole company together.
	f.Envs["prod"].Fallthrough.By = "company"
	a := Evaluate(f, "prod", User{Key: "a", Attrs: map[string]any{"company": "acme"}}, nil)
	b := Evaluate(f, "prod", User{Key: "b", Attrs: map[string]any{"company": "acme"}}, nil)
	if a.Bucket != b.Bucket {
		t.Fatal("same company, different buckets")
	}
	if Bucket("one", "u") == Bucket("two", "u") && Bucket("one", "v") == Bucket("two", "v") {
		t.Fatal("flags share buckets")
	}
}

func TestOperators(t *testing.T) {
	u := User{Key: "k", Attrs: map[string]any{"plan": "pro", "seats": 12.0, "tags": []any{"a", "beta"}, "admin": true, "name": "Ada Lovelace", "ver": "2.10.1"}}
	cases := []struct {
		c    Condition
		want bool
	}{
		{Condition{Attr: "plan", Op: "is", Values: []string{"free", "pro"}}, true},
		{Condition{Attr: "plan", Op: "is", Values: []string{"pro"}, Negate: true}, false},
		{Condition{Attr: "tags", Op: "in", Values: []string{"beta"}}, true},
		{Condition{Attr: "name", Op: "contains", Values: []string{"Love"}}, true},
		{Condition{Attr: "name", Op: "starts_with", Values: []string{"Ada"}}, true},
		{Condition{Attr: "name", Op: "matches", Values: []string{`^A\w+ L`}}, true},
		{Condition{Attr: "seats", Op: "gte", Values: []string{"12"}}, true},
		{Condition{Attr: "seats", Op: "gt", Values: []string{"12"}}, false},
		{Condition{Attr: "seats", Op: "lt", Values: []string{"x"}}, false},
		{Condition{Attr: "admin", Op: "is", Values: []string{"true"}}, true},
		{Condition{Attr: "ver", Op: "version_gte", Values: []string{"2.9"}}, true},
		{Condition{Attr: "ver", Op: "version_lt", Values: []string{"2.10.1"}}, false},
		{Condition{Attr: "missing", Op: "exists"}, false},
		{Condition{Attr: "missing", Op: "exists", Negate: true}, true},
		{Condition{Attr: "key", Op: "is", Values: []string{"k"}}, true},
		{Condition{Attr: "missing", Op: "is", Values: []string{""}}, false},
		{Condition{Op: "in_segment", Values: []string{"loopy"}}, false},
	}
	for i, c := range cases {
		if got := c.c.Match(u, segs); got != c.want {
			t.Errorf("%d %+v: %v", i, c.c, got)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := checkout().Validate(envs, segs); err != nil {
		t.Fatal(err)
	}
	bad := func(edit func(*Flag), want string) {
		t.Helper()
		f := checkout()
		edit(f)
		err := f.Validate(envs, segs)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	bad(func(f *Flag) { f.Key = "Bad Key" }, "lower-case")
	bad(func(f *Flag) { f.Kind = "color" }, "kind")
	bad(func(f *Flag) { f.Variants = f.Variants[:1] }, "at least two")
	bad(func(f *Flag) { f.Variants[1].Name = "off" }, "used twice")
	bad(func(f *Flag) { f.Variants[1].Value = json.RawMessage(`"yes"`) }, "not a bool")
	bad(func(f *Flag) { f.Variants[1].Value = json.RawMessage(`{`) }, "not JSON")
	bad(func(f *Flag) { delete(f.Envs, "dev") }, "dev: no configuration")
	bad(func(f *Flag) { f.Envs["qa"] = f.Envs["dev"] }, `"qa" does not exist`)
	bad(func(f *Flag) { f.Envs["dev"].Off = "maybe" }, "off variant")
	bad(func(f *Flag) { f.Envs["prod"].Fallthrough.Rollout[0].Weight = 30000 }, "add up to 105%")
	bad(func(f *Flag) { f.Envs["prod"].Fallthrough.Variant = "on" }, "not both")
	bad(func(f *Flag) { f.Envs["dev"].Fallthrough = Serve{} }, "serve nothing")
	bad(func(f *Flag) { f.Envs["prod"].Rules[1].ID = "staff" }, "used twice")
	bad(func(f *Flag) { f.Envs["prod"].Rules[0].Conditions = nil }, "no conditions")
	bad(func(f *Flag) { f.Envs["prod"].Rules[0].Conditions[0].Op = "near" }, "operator")
	bad(func(f *Flag) {
		f.Envs["prod"].Rules[0].Conditions[0].Op = "matches"
		f.Envs["prod"].Rules[0].Conditions[0].Values = []string{"("}
	}, "regular expression")
	bad(func(f *Flag) { f.Envs["prod"].Rules[0].Conditions[0].Op = "gt" }, "not a number")
	bad(func(f *Flag) { f.Envs["prod"].Rules[1].Conditions[0].Values = []string{"four"} }, "not a version")
	bad(func(f *Flag) { f.Envs["prod"].Rules[2].Conditions[0].Values = []string{"gamma"} }, `segment "gamma"`)
	bad(func(f *Flag) { f.Envs["prod"].Rules[0].Conditions[0].Values = nil }, "no values")
	bad(func(f *Flag) { f.Envs["prod"].Rules[0].Serve.Variant = "both" }, `variant "both"`)
}

func TestHelpers(t *testing.T) {
	for in, want := range map[int]string{25000: "25", 33333: "33.333", 100000: "100", 500: "0.5"} {
		if got := Percent(in); got != want {
			t.Errorf("Percent(%d) = %s", in, got)
		}
	}
	for _, ok := range []string{"new-checkout", "a", "x.y_z-1"} {
		if !ValidKey(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "-x", "A", "a b", strings.Repeat("a", 65)} {
		if ValidKey(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if v, ok := parseVersion("v1.2.3-beta+5"); !ok || v != [3]int{1, 2, 3} {
		t.Error(v)
	}
	for _, bad := range []string{"", "1.2.3.4", "a.b", "-1"} {
		if _, ok := parseVersion(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}
