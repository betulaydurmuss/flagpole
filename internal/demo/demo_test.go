package demo

import (
	"context"
	"testing"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

func TestLoad(t *testing.T) {
	st, err := store.Open("", Envs)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
	if err := Load(st, now, 1); err != nil {
		t.Fatal(err)
	}
	flags := st.Flags()
	if len(flags) != 9 || len(st.Segments()) != 2 {
		t.Fatalf("%d flags, %d segments", len(flags), len(st.Segments()))
	}
	nc, _ := st.Flag("new-checkout")
	p := nc.Envs["prod"]
	if !p.On || len(p.Rules) != 2 || p.Fallthrough.Rollout[0].Weight != 25000 || nc.Version < 6 {
		t.Fatalf("new-checkout %+v", p)
	}
	if lx, _ := st.Flag("legacy-export"); !lx.Archived {
		t.Fatal("legacy-export not archived")
	}
	log := st.Audit("new-checkout", 0)
	if len(log) < 6 || log[0].Summary[0] != "prod: everyone else on 10% / off 90% -> on 25% / off 75%" {
		t.Fatalf("%+v", log[0])
	}
	first := st.Audit("", 0)
	oldest := first[len(first)-1]
	if !oldest.Time.Before(now.AddDate(0, 0, -30)) || first[0].Time.After(now) {
		t.Fatalf("history from %v to %v", oldest.Time, first[0].Time)
	}
	actors := map[string]bool{}
	for _, e := range first {
		actors[e.Actor] = true
	}
	if !actors["ada"] || !actors["grace"] || !actors["ken"] {
		t.Fatalf("actors %v", actors)
	}

	hours := st.Usage().Hours("search-ranker", "prod", now, 24)
	total := 0
	for _, h := range hours {
		total += h.Total
	}
	if total < 30000 || len(hours[23].Variants) != 3 {
		t.Fatalf("search-ranker prod: %d in a day, last hour %v", total, hours[23].Variants)
	}
	if q := st.Usage().Quiet([]string{"legacy-export", "dark-mode"}, now, 24); len(q) != 1 || q[0] != "legacy-export" {
		t.Fatalf("quiet %v", q)
	}

	// The rules do what the descriptions say.
	staff, _ := st.Evaluate("prod", flag.User{Key: "x", Attrs: map[string]any{"email": "a@shop.example"}}, []string{"new-checkout", "max-upload-mb"})
	if staff["new-checkout"].Rule != "staff" {
		t.Fatalf("%+v", staff)
	}
	team, _ := st.Evaluate("prod", flag.User{Key: "x", Attrs: map[string]any{"plan": "team"}}, []string{"max-upload-mb", "dark-mode"})
	if string(team["max-upload-mb"].Value) != "200" || team["dark-mode"].Variant != "on" {
		t.Fatalf("%+v", team)
	}
}

func TestTraffic(t *testing.T) {
	st, _ := store.Open("", Envs)
	if err := Load(st, time.Now(), 2); err != nil {
		t.Fatal(err)
	}
	before := st.Usage().Totals("dark-mode", time.Now(), 1)["prod"]
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	Traffic(ctx, st, 1)
	if after := st.Usage().Totals("dark-mode", time.Now(), 1)["prod"]; after <= before {
		t.Fatalf("no traffic: %d -> %d", before, after)
	}
}
