// Package demo fills a store for `flagpole serve -demo`: the flags of an
// invented shop in three environments, a month of changes made by its
// team, a day of evaluations, and live traffic.
package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

// Envs are the demo's environments.
var Envs = []string{"dev", "staging", "prod"}

func v(name, value string) flag.Variant {
	return flag.Variant{Name: name, Value: json.RawMessage(value)}
}

func on(variant string) flag.Serve { return flag.Serve{Variant: variant} }

func split(pairs ...any) flag.Serve {
	s := flag.Serve{}
	for i := 0; i+1 < len(pairs); i += 2 {
		s.Rollout = append(s.Rollout, flag.Weight{Variant: pairs[i].(string), Weight: pairs[i+1].(int) * 1000})
	}
	return s
}

func cond(attr, op string, values ...string) flag.Condition {
	return flag.Condition{Attr: attr, Op: op, Values: values}
}

func everywhere(off string, serve flag.Serve, onIn ...string) map[string]*flag.Config {
	m := map[string]*flag.Config{}
	for _, e := range Envs {
		c := &flag.Config{Off: off, Fallthrough: serve}
		for _, o := range onIn {
			if o == e {
				c.On = true
			}
		}
		m[e] = c
	}
	return m
}

// step is one change in the demo's history.
type step struct {
	daysAgo float64
	actor   string
	do      func(*store.Store) error
}

// Load writes the demo into an empty store, ending at now.
func Load(st *store.Store, now time.Time, seed uint64) error {
	var at time.Time
	st.SetClock(func() time.Time { return at })
	defer st.SetClock(time.Now)
	update := func(key, actor string, edit func(*flag.Flag)) func(*store.Store) error {
		return func(s *store.Store) error {
			_, err := s.UpdateFlag(key, 0, actor, func(f *flag.Flag) error { edit(f); return nil })
			return err
		}
	}
	create := func(f *flag.Flag) func(*store.Store) error {
		return func(s *store.Store) error { _, err := s.CreateFlag(f, ""); return err }
	}
	steps := []step{
		{31, "ada", func(s *store.Store) error {
			_, err := s.PutSegment(&flag.Segment{Key: "staff", Name: "Shop staff", Description: "Everyone with a shop address.",
				Rules: [][]flag.Condition{{cond("email", "ends_with", "@shop.example")}}}, 0, "ada")
			return err
		}},
		{31, "ada", func(s *store.Store) error {
			_, err := s.PutSegment(&flag.Segment{Key: "beta-testers", Name: "Beta testers", Description: "Customers who asked to try things first, and our partners.",
				Included: []string{"u-1001", "u-1002", "u-1003", "u-1004", "u-1005"},
				Rules:    [][]flag.Condition{{cond("email", "ends_with", "@partner.example")}}}, 0, "ada")
			return err
		}},
		{30, "ada", create(&flag.Flag{Key: "new-checkout", Name: "New checkout", Description: "The one-page checkout that replaces the three-step one.", Kind: flag.Bool, Tags: []string{"checkout", "release"},
			Variants: []flag.Variant{v("off", "false"), v("on", "true")}, Envs: everywhere("off", on("on"), "dev")})},
		{29, "ada", create(&flag.Flag{Key: "dark-mode", Name: "Dark mode", Description: "Dark theme for paying customers first.", Kind: flag.Bool, Tags: []string{"ui"},
			Variants: []flag.Variant{v("off", "false"), v("on", "true")}, Envs: everywhere("off", on("off"), "dev", "staging", "prod")})},
		{28, "grace", create(&flag.Flag{Key: "search-ranker", Name: "Search ranking", Description: "Which ranking model orders search results.", Kind: flag.String, Tags: []string{"search", "experiment"},
			Variants: []flag.Variant{v("v1", `"bm25"`), v("v2", `"bm25-clicks"`), v("v3", `"vector-hybrid"`)}, Envs: everywhere("v1", on("v1"), "dev", "staging", "prod")})},
		{27, "grace", create(&flag.Flag{Key: "max-upload-mb", Name: "Upload limit", Description: "Largest product photo upload, by plan.", Kind: flag.Number, Tags: []string{"limits"},
			Variants: []flag.Variant{v("small", "10"), v("medium", "50"), v("large", "200")}, Envs: everywhere("small", on("small"), "dev", "staging", "prod")})},
		{26, "ken", create(&flag.Flag{Key: "pricing-page", Name: "Pricing page layout", Kind: flag.JSON, Tags: []string{"experiment", "growth"},
			Variants: []flag.Variant{v("control", `{"layout":"monthly-first","badge":null}`), v("annual", `{"layout":"annual-first","badge":"save 20%"}`)}, Envs: everywhere("control", on("control"), "dev", "staging")})},
		{25, "ken", create(&flag.Flag{Key: "mobile-sync", Name: "Background sync in the app", Description: "Needs app 4.2 or later.", Kind: flag.Bool, Tags: []string{"mobile"},
			Variants: []flag.Variant{v("off", "false"), v("on", "true")}, Envs: everywhere("off", on("off"), "dev", "staging", "prod")})},
		{24, "ada", create(&flag.Flag{Key: "legacy-export", Name: "Old CSV export", Description: "Replaced by the reports page.", Kind: flag.Bool, Tags: []string{"cleanup"},
			Variants: []flag.Variant{v("off", "false"), v("on", "true")}, Envs: everywhere("off", on("on"), "dev", "staging", "prod")})},
		{22, "grace", create(&flag.Flag{Key: "recommendations-v2", Name: "Recommendations v2", Description: "New \"you may also like\" model, rolled out by company so teams see the same thing.", Kind: flag.Bool, Tags: []string{"experiment"},
			Variants: []flag.Variant{v("off", "false"), v("on", "true")}, Envs: everywhere("off", on("on"), "dev")})},
		{20, "ken", create(&flag.Flag{Key: "holiday-banner", Name: "Holiday banner", Kind: flag.String, Tags: []string{"marketing"},
			Variants: []flag.Variant{v("none", `""`), v("winter", `"Winter sale: 20% off everything"`), v("gifts", `"Free gift wrapping until the 24th"`)}, Envs: everywhere("none", on("winter"), "dev", "staging")})},

		{29, "ada", update("dark-mode", "ada", func(f *flag.Flag) {
			f.Envs["prod"].Rules = []flag.Rule{{ID: "paid", Description: "Paying plans", Conditions: []flag.Condition{cond("plan", "in", "pro", "team")}, Serve: on("on")}}
		})},
		{27, "grace", update("max-upload-mb", "grace", func(f *flag.Flag) {
			f.Envs["prod"].Rules = []flag.Rule{
				{ID: "team", Conditions: []flag.Condition{cond("plan", "is", "team")}, Serve: on("large")},
				{ID: "pro", Conditions: []flag.Condition{cond("plan", "is", "pro")}, Serve: on("medium")},
			}
		})},
		{25, "ken", update("mobile-sync", "ken", func(f *flag.Flag) {
			f.Envs["prod"].Rules = []flag.Rule{{ID: "new-app", Conditions: []flag.Condition{cond("app_version", "version_gte", "4.2")}, Serve: on("on")}}
		})},
		{21, "ada", update("new-checkout", "ada", func(f *flag.Flag) { f.Envs["staging"].On = true })},
		{19, "ada", update("new-checkout", "ada", func(f *flag.Flag) {
			c := f.Envs["prod"]
			c.Rules = []flag.Rule{
				{ID: "staff", Description: "Staff try it first", Conditions: []flag.Condition{{Op: "in_segment", Values: []string{"staff"}}}, Serve: on("on")},
				{ID: "beta", Conditions: []flag.Condition{{Op: "in_segment", Values: []string{"beta-testers"}}}, Serve: on("on")},
			}
			c.Fallthrough = on("off")
		})},
		{18, "ada", update("new-checkout", "ada", func(f *flag.Flag) { f.Envs["prod"].On = true })},
		{16, "grace", update("search-ranker", "grace", func(f *flag.Flag) { f.Envs["prod"].Fallthrough = split("v1", 80, "v2", 20) })},
		{14, "ada", update("new-checkout", "ada", func(f *flag.Flag) { f.Envs["prod"].Fallthrough = split("on", 5, "off", 95) })},
		{12, "ken", update("pricing-page", "ken", func(f *flag.Flag) {
			f.Envs["prod"].On = true
			f.Envs["prod"].Fallthrough = split("control", 50, "annual", 50)
		})},
		{11, "grace", update("search-ranker", "grace", func(f *flag.Flag) {
			f.Envs["staging"].Fallthrough = on("v3")
			f.Envs["prod"].Fallthrough = split("v1", 50, "v2", 30, "v3", 20)
		})},
		{10, "ada", update("new-checkout", "ada", func(f *flag.Flag) { f.Envs["prod"].Fallthrough = split("on", 10, "off", 90) })},
		{9, "grace", update("recommendations-v2", "grace", func(f *flag.Flag) {
			f.Envs["staging"].On = true
			f.Envs["prod"].On = true
			f.Envs["prod"].Fallthrough = flag.Serve{Rollout: []flag.Weight{{Variant: "on", Weight: 5000}, {Variant: "off", Weight: 95000}}, By: "company"}
		})},
		{7, "ken", update("legacy-export", "ken", func(f *flag.Flag) {
			for _, c := range f.Envs {
				c.On = false
			}
		})},
		{6, "ada", update("new-checkout", "ada", func(f *flag.Flag) { f.Envs["prod"].Fallthrough = split("on", 25, "off", 75) })},
		{4, "ada", update("legacy-export", "ada", func(f *flag.Flag) { f.Archived = true })},
		{3, "ken", update("holiday-banner", "ken", func(f *flag.Flag) { f.Envs["staging"].Fallthrough = on("gifts") })},
		{2, "grace", update("dark-mode", "grace", func(f *flag.Flag) {
			f.Envs["prod"].Rules = append(f.Envs["prod"].Rules, flag.Rule{ID: "beta", Conditions: []flag.Condition{{Op: "in_segment", Values: []string{"beta-testers"}}}, Serve: on("on")})
		})},
		{0.2, "ken", update("holiday-banner", "ken", func(f *flag.Flag) { f.Envs["prod"].Off = "none" })},
	}
	for i, s := range steps {
		// Spread steps across the working day, and keep their order.
		at = now.Add(-time.Duration(s.daysAgo * 24 * float64(time.Hour))).Add(time.Duration(i) * time.Minute)
		if err := s.do(st); err != nil {
			return fmt.Errorf("demo step %d: %w", i, err)
		}
	}
	usage(st, now, seed)
	return nil
}

// usage fills a day of evaluation counts that follow the shop's traffic:
// quiet at night, busy in the evening.
func usage(st *store.Store, now time.Time, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, seed^0xf1a9)) //nolint:gosec // invented counts
	busy := map[string]float64{"new-checkout": 900, "search-ranker": 2600, "dark-mode": 1800, "max-upload-mb": 140, "pricing-page": 320, "mobile-sync": 700, "recommendations-v2": 1200, "holiday-banner": 1500}
	snaps := map[string]store.Snapshot{}
	for _, env := range Envs {
		snaps[env], _ = st.Snapshot(env)
	}
	for h := 23; h >= 0; h-- {
		hour := now.Add(-time.Duration(h) * time.Hour)
		local := float64(hour.Hour())
		wave := 0.35 + 0.65*math.Pow(math.Sin((local-4)/24*math.Pi), 2)
		for key, base := range busy {
			for _, env := range Envs {
				scale := map[string]float64{"dev": 0.02, "staging": 0.08, "prod": 1}[env]
				n := int(base * scale * wave * (0.85 + rng.Float64()*0.3))
				f := snaps[env].Flags[key]
				if f == nil || n == 0 {
					continue
				}
				// Evaluate a sample of users and share the hour's count out
				// the way they fell, so a day of traffic takes no time.
				const sample = 40
				for i := range sample {
					u := flag.User{Key: fmt.Sprintf("u-%d", 1000+rng.IntN(9000)), Attrs: user(rng)}
					r := flag.Evaluate(f, env, u, snaps[env].Segments)
					share := n / sample
					if i < n%sample {
						share++
					}
					if share > 0 {
						st.Usage().Count(key, env, r.Variant, hour, share)
					}
				}
			}
		}
	}
}

func user(rng *rand.Rand) map[string]any {
	plans := []string{"free", "free", "free", "pro", "pro", "team"}
	attrs := map[string]any{
		"plan":        plans[rng.IntN(len(plans))],
		"country":     []string{"TR", "DE", "US", "NL", "GB"}[rng.IntN(5)],
		"app_version": fmt.Sprintf("4.%d.%d", rng.IntN(5), rng.IntN(10)),
		"company":     fmt.Sprintf("org-%d", rng.IntN(400)),
	}
	switch rng.IntN(30) {
	case 0:
		attrs["email"] = "someone@shop.example"
	case 1:
		attrs["email"] = "tester@partner.example"
	default:
		attrs["email"] = fmt.Sprintf("customer%d@mail.example", rng.IntN(100000))
	}
	return attrs
}

// Traffic evaluates flags for invented users until ctx is done, as the
// shop's servers would.
func Traffic(ctx context.Context, st *store.Store, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, seed+3)) //nolint:gosec // invented traffic
	t := time.NewTicker(150 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		u := flag.User{Key: fmt.Sprintf("u-%d", 1000+rng.IntN(9000)), Attrs: user(rng)}
		env := "prod"
		if rng.IntN(10) == 0 {
			env = "staging"
		}
		_, _ = st.Evaluate(env, u, nil)
	}
}
