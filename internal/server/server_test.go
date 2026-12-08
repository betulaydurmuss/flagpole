package server

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

type fixture struct {
	srv *httptest.Server
	st  *store.Store
	sdk string
}

func setup(t *testing.T, opt Options) *fixture {
	t.Helper()
	st, err := store.Open("", []string{"dev", "prod"})
	if err != nil {
		t.Fatal(err)
	}
	f := &flag.Flag{Key: "new-checkout", Kind: flag.Bool, Variants: []flag.Variant{{Name: "off", Value: json.RawMessage("false")}, {Name: "on", Value: json.RawMessage("true")}},
		Envs: map[string]*flag.Config{"prod": {On: true, Off: "off", Rules: []flag.Rule{{ID: "staff", Conditions: []flag.Condition{{Attr: "email", Op: "ends_with", Values: []string{"@example.com"}}}, Serve: flag.Serve{Variant: "on"}}}, Fallthrough: flag.Serve{Variant: "off"}}}}
	if _, err := st.CreateFlag(f, "ada"); err != nil {
		t.Fatal(err)
	}
	opt.Store = st
	opt.Heartbeat = 50 * time.Millisecond
	fx := &fixture{st: st, sdk: st.Envs()[1].SDKKey, srv: httptest.NewServer(New(opt))}
	t.Cleanup(fx.srv.Close)
	return fx
}

func (f *fixture) do(t *testing.T, method, path, body string, hdr map[string]string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

var act = map[string]string{ActionHeader: "1", ActorHeader: "grace"}

func TestPanelAPI(t *testing.T) {
	f := setup(t, Options{Meta: Meta{Mode: "demo"}})
	code, b, _ := f.do(t, "GET", "/api/flags", "", nil)
	if code != 200 || !strings.Contains(b, `"key":"new-checkout"`) || !strings.Contains(b, `"usage":{}`) {
		t.Fatalf("%d %s", code, b)
	}
	if code, _, _ := f.do(t, "POST", "/api/flags/new-checkout/toggle", `{"env":"dev","on":true}`, nil); code != 403 {
		t.Fatalf("no action header: %d", code)
	}
	code, b, _ = f.do(t, "POST", "/api/flags/new-checkout/toggle", `{"env":"dev","on":true}`, act)
	if code != 200 || !strings.Contains(b, `"version":2`) {
		t.Fatalf("toggle %d %s", code, b)
	}
	if code, _, _ := f.do(t, "POST", "/api/flags/new-checkout/toggle", `{"env":"qa","on":true}`, act); code != 404 {
		t.Fatalf("unknown env %d", code)
	}
	if code, _, _ := f.do(t, "POST", "/api/flags/new-checkout/toggle", `{"env":"dev","on":true,"x":1}`, act); code != 400 {
		t.Fatalf("unknown field %d", code)
	}

	newFlag := `{"key":"banner","kind":"string","variants":[{"name":"plain","value":"\"Welcome\""},{"name":"sale","value":"\"20% off today\""}]}`
	if code, b, _ = f.do(t, "POST", "/api/flags", newFlag, act); code != 201 {
		t.Fatalf("create %d %s", code, b)
	}
	if code, _, _ = f.do(t, "POST", "/api/flags", newFlag, act); code != 409 {
		t.Fatalf("duplicate %d", code)
	}
	if code, _, _ = f.do(t, "POST", "/api/flags", `{"key":"x","kind":"bool","variants":[]}`, act); code != 422 {
		t.Fatalf("invalid %d", code)
	}

	code, b, _ = f.do(t, "GET", "/api/flags/new-checkout", "", nil)
	var d struct {
		Version int                     `json:"version"`
		Envs    map[string]*flag.Config `json:"envs"`
		Hours   map[string][]store.Hour `json:"hours"`
		History []store.Entry           `json:"history"`
	}
	if err := json.Unmarshal([]byte(b), &d); err != nil || code != 200 {
		t.Fatalf("%d %v", code, err)
	}
	if d.Version != 2 || len(d.Hours["prod"]) != 24 || len(d.History) != 2 || d.History[0].Actor != "grace" {
		t.Fatalf("%+v", d)
	}
	d.Envs["prod"].Fallthrough = flag.Serve{Rollout: []flag.Weight{{Variant: "on", Weight: 50000}, {Variant: "off", Weight: 50000}}}
	put, _ := json.Marshal(map[string]any{"version": 2, "flag": map[string]any{"variants": []flag.Variant{{Name: "off", Value: json.RawMessage("false")}, {Name: "on", Value: json.RawMessage("true")}}, "envs": d.Envs, "name": "New checkout"}})
	if code, b, _ = f.do(t, "PUT", "/api/flags/new-checkout", string(put), act); code != 200 || !strings.Contains(b, `"version":3`) {
		t.Fatalf("update %d %s", code, b)
	}
	if code, _, _ = f.do(t, "PUT", "/api/flags/new-checkout", string(put), act); code != 409 {
		t.Fatalf("stale update %d", code)
	}
	if code, _, _ = f.do(t, "PUT", "/api/flags/new-checkout", `{"flag":{}}`, act); code != 400 {
		t.Fatalf("no version %d", code)
	}
	if code, b, _ = f.do(t, "POST", "/api/flags/banner/archive", `{"archived":true}`, act); code != 200 || !strings.Contains(b, `"archived":true`) {
		t.Fatalf("archive %d %s", code, b)
	}
	_, b, _ = f.do(t, "GET", "/api/flags?archived=1", "", nil)
	if !strings.Contains(b, "banner") || strings.Contains(b, "new-checkout") {
		t.Fatalf("archived list %s", b)
	}

	if code, b, _ = f.do(t, "PUT", "/api/segments/beta", `{"segment":{"included":["u-1"]},"version":0}`, act); code != 200 || !strings.Contains(b, `"key":"beta"`) {
		t.Fatalf("segment %d %s", code, b)
	}
	_, b, _ = f.do(t, "GET", "/api/segments", "", nil)
	if !strings.Contains(b, "u-1") {
		t.Fatal(b)
	}
	_, b, _ = f.do(t, "GET", "/api/audit?n=2", "", nil)
	var log []store.Entry
	_ = json.Unmarshal([]byte(b), &log)
	if len(log) != 2 || log[0].Segment != "beta" {
		t.Fatalf("%+v", log)
	}
	code, b, _ = f.do(t, "POST", "/api/try", `{"env":"prod","flag":"new-checkout","user":{"key":"x","attrs":{"email":"ada@example.com"}}}`, nil)
	if code != 200 || !strings.Contains(b, `"rule":"staff"`) {
		t.Fatalf("try %d %s", code, b)
	}
	if code, _, _ = f.do(t, "POST", "/api/try", `{"env":"prod","flag":"nope","user":{"key":"x"}}`, nil); code != 404 {
		t.Fatal(code)
	}
	if code, _, _ := f.do(t, "GET", "/", "", nil); code != 200 {
		t.Fatal(code)
	}
}

func TestSDK(t *testing.T) {
	f := setup(t, Options{})
	if code, _, _ := f.do(t, "GET", "/sdk/v1/snapshot", "", nil); code != 401 {
		t.Fatalf("no key %d", code)
	}
	auth := map[string]string{"Authorization": "Bearer " + f.sdk}
	code, b, h := f.do(t, "GET", "/sdk/v1/snapshot", "", auth)
	if code != 200 || !strings.Contains(b, `"env":"prod"`) || h.Get("ETag") != `"1"` {
		t.Fatalf("%d %s %v", code, b, h)
	}
	if code, _, _ := f.do(t, "GET", "/sdk/v1/snapshot", "", map[string]string{"Authorization": "Bearer " + f.sdk, "If-None-Match": `"1"`}); code != 304 {
		t.Fatalf("not modified %d", code)
	}
	code, b, _ = f.do(t, "POST", "/sdk/v1/evaluate", `{"user":{"key":"u","attrs":{"email":"x@example.com"}}}`, auth)
	if code != 200 || !strings.Contains(b, `"variant":"on"`) {
		t.Fatalf("evaluate %d %s", code, b)
	}
	if code, _, _ := f.do(t, "POST", "/sdk/v1/evaluate", `{"user":{}}`, auth); code != 400 {
		t.Fatal("user without a key")
	}
	if code, b, _ = f.do(t, "POST", "/sdk/v1/usage", `{"counts":{"new-checkout":{"on":5,"off":-3}}}`, auth); code != 202 || !strings.Contains(b, `"counted":5`) {
		t.Fatalf("usage %d %s", code, b)
	}
	if tot := f.st.Usage().Totals("new-checkout", time.Now(), 1); tot["prod"] != 6 {
		t.Fatalf("usage counted %v", tot)
	}
	// The panel token does not open SDK routes, nor SDK keys the panel.
	g := setup(t, Options{Token: "panel"})
	if code, _, _ := g.do(t, "GET", "/sdk/v1/snapshot", "", map[string]string{"Authorization": "Bearer panel"}); code != 401 {
		t.Fatal("panel token opened the sdk")
	}
	if code, _, _ := g.do(t, "GET", "/api/flags", "", map[string]string{"Authorization": "Bearer " + g.sdk}); code != 401 {
		t.Fatal("sdk key opened the panel")
	}
	if code, _, _ := g.do(t, "GET", "/api/flags?token=panel", "", nil); code != 200 {
		t.Fatal("panel token refused")
	}
}

func TestReadOnly(t *testing.T) {
	f := setup(t, Options{ReadOnly: true})
	if code, b, _ := f.do(t, "POST", "/api/flags/new-checkout/toggle", `{"env":"dev","on":true}`, act); code != 403 || !strings.Contains(b, "read-only") {
		t.Fatalf("%d %s", code, b)
	}
	if _, b, _ := f.do(t, "GET", "/api/meta", "", nil); !strings.Contains(b, `"read_only":true`) {
		t.Fatal(b)
	}
}

func TestStreams(t *testing.T) {
	f := setup(t, Options{})
	req, _ := http.NewRequest("GET", f.srv.URL+"/sdk/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+f.sdk)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if sc.Text() == "event: hello" {
			break
		}
	}
	if _, err := f.st.Toggle("new-checkout", "prod", false, "ada"); err != nil {
		t.Fatal(err)
	}
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "data:") && strings.Contains(sc.Text(), `"key":"new-checkout"`) {
			return
		}
	}
	t.Fatal("no change event")
}
