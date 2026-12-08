package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/demo"
	"github.com/betulaydurmuss/flagpole/internal/flag"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

func call(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func dataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir, demo.Envs)
	if err != nil {
		t.Fatal(err)
	}
	if err := demo.Load(st, time.Now(), 1); err != nil {
		t.Fatal(err)
	}
	f := &flag.Flag{Key: "done-everywhere", Kind: flag.Bool, Variants: []flag.Variant{{Name: "off", Value: json.RawMessage("false")}, {Name: "on", Value: json.RawMessage("true")}}}
	if _, err := st.CreateFlag(f, "t"); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUsage(t *testing.T) {
	if code, _, stderr := call(); code != 2 || !strings.Contains(stderr, "cleanup") {
		t.Fatalf("%d %s", code, stderr)
	}
	if code, out, _ := call("version"); code != 0 || out != "flagpole dev\n" {
		t.Fatal(out)
	}
}

func TestEval(t *testing.T) {
	dir := dataDir(t)
	code, out, stderr := call("eval", "-data", dir, "-user", "u-7", "-attr", "plan=team", "-attr", "email=a@shop.example", "new-checkout", "max-upload-mb", "search-ranker")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	for _, want := range []string{"new-checkout   on", "rule staff", "max-upload-mb  large    200", "search-ranker", "fallthrough (bucket"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	code, out, _ = call("eval", "-data", dir, "-user", "u-7", "-env", "staging", "-format", "json")
	var rs []flag.Result
	if code != 0 || json.Unmarshal([]byte(out), &rs) != nil || len(rs) != 9 {
		t.Fatalf("%d %d\n%s", code, len(rs), out)
	}
	if code, _, stderr := call("eval", "-data", dir, "x"); code != 1 || !strings.Contains(stderr, "-user is needed") {
		t.Fatal(stderr)
	}
	if code, _, stderr := call("eval", "-data", dir, "-user", "u", "nope"); code != 1 || !strings.Contains(stderr, `no flag "nope"`) {
		t.Fatal(stderr)
	}
	if code, _, stderr := call("eval", "-data", dir, "-user", "u", "-env", "qa"); code != 1 || !strings.Contains(stderr, "qa") {
		t.Fatal(stderr)
	}
	if code, _, stderr := call("eval", "-data", t.TempDir(), "-user", "u"); code != 1 || !strings.Contains(stderr, "no flags.json") {
		t.Fatal(stderr)
	}
	if code, _, _ := call("eval", "-attr", "novalue", "-user", "u"); code == 0 {
		t.Fatal("bad attr")
	}
}

func TestCleanupKeys(t *testing.T) {
	dir := dataDir(t)
	code, out, _ := call("cleanup", "-data", dir)
	if code != 0 || !strings.Contains(out, "legacy-export    archived") || !strings.Contains(out, "done-everywhere  off everywhere, serving off") || strings.Contains(out, "new-checkout") {
		t.Fatalf("%d\n%s", code, out)
	}
	code, out, _ = call("keys", "-data", dir)
	if code != 0 || strings.Count(out, "sdk-") != 3 || !strings.HasPrefix(out, "dev ") {
		t.Fatalf("%q", out)
	}
}

func TestSettled(t *testing.T) {
	f := &flag.Flag{Envs: map[string]*flag.Config{
		"a": {On: true, Off: "off", Fallthrough: flag.Serve{Variant: "on"}},
		"b": {On: true, Off: "off", Fallthrough: flag.Serve{Variant: "on"}},
	}}
	if settled(f) != "everyone everywhere gets on" {
		t.Fatal(settled(f))
	}
	f.Envs["b"].Rules = []flag.Rule{{ID: "r"}}
	if settled(f) != "" {
		t.Fatal("rules still decide")
	}
	f.Envs["b"].Rules = nil
	f.Envs["b"].On = false
	if settled(f) != "" {
		t.Fatal("on in one, off in another")
	}
}

func TestListen(t *testing.T) {
	if err := checkListen("127.0.0.1:1", false); err != nil {
		t.Fatal(err)
	}
	if err := checkListen("0.0.0.0:1", false); err == nil {
		t.Fatal("any address")
	}
	if code, _, stderr := call("serve", "-addr", "0.0.0.0:0", "-listen-any"); code != 1 || !strings.Contains(stderr, "needs -token") {
		t.Fatalf("%d %s", code, stderr)
	}
	if got := panelURL("127.0.0.1:8753", "t"); got != "http://127.0.0.1:8753/?token=t" {
		t.Fatal(got)
	}
	if l := splitList(" a, ,b "); len(l) != 2 || l[1] != "b" {
		t.Fatal(l)
	}
}
