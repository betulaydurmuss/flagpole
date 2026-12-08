package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
)

// Entry is one change in the audit log.
type Entry struct {
	ID      int             `json:"id"`
	Time    time.Time       `json:"time"`
	Actor   string          `json:"actor"`
	Action  string          `json:"action"`
	Flag    string          `json:"flag,omitempty"`
	Segment string          `json:"segment,omitempty"`
	Env     string          `json:"env,omitempty"`
	Summary []string        `json:"summary"`
	Before  json.RawMessage `json:"before,omitempty"`
	After   json.RawMessage `json:"after,omitempty"`
}

// record appends to the log; the caller holds the lock.
func (s *Store) record(e Entry) {
	s.seq++
	e.ID = s.seq
	e.Time = s.now().UTC()
	if e.Actor == "" {
		e.Actor = "someone"
	}
	s.audit = append(s.audit, e)
	if s.dir == "" {
		return
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "audit.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	b, _ := json.Marshal(e)
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
}

// Audit returns the newest n entries, optionally for one flag or segment.
func (s *Store) Audit(subject string, n int) []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Entry{}
	for i := len(s.audit) - 1; i >= 0 && (n <= 0 || len(out) < n); i-- {
		e := s.audit[i]
		if subject != "" && e.Flag != subject && e.Segment != subject {
			continue
		}
		out = append(out, e)
	}
	return out
}

// changedEnv names the one environment a change touched, if only one.
func changedEnv(a, b *flag.Flag) string {
	env := ""
	for k := range b.Envs {
		if string(raw(a.Envs[k])) != string(raw(b.Envs[k])) {
			if env != "" {
				return ""
			}
			env = k
		}
	}
	return env
}

// Describe writes the differences between two versions of a flag in a
// few words each, so the history reads like a log of decisions.
func Describe(a, b *flag.Flag) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if a.Name != b.Name {
		add("renamed to %q", b.Name)
	}
	if a.Description != b.Description {
		add("description changed")
	}
	if a.Archived != b.Archived {
		if b.Archived {
			add("archived")
		} else {
			add("brought back from the archive")
		}
	}
	if strings.Join(a.Tags, ",") != strings.Join(b.Tags, ",") {
		add("tags now %s", orNone(strings.Join(b.Tags, ", ")))
	}
	if string(raw(a.Variants)) != string(raw(b.Variants)) {
		av, bv := map[string]string{}, map[string]string{}
		for _, v := range a.Variants {
			av[v.Name] = string(v.Value)
		}
		for _, v := range b.Variants {
			bv[v.Name] = string(v.Value)
			if old, ok := av[v.Name]; !ok {
				add("variant %s added", v.Name)
			} else if old != string(v.Value) {
				add("variant %s now %s", v.Name, v.Value)
			}
		}
		for _, v := range a.Variants {
			if _, ok := bv[v.Name]; !ok {
				add("variant %s removed", v.Name)
			}
		}
	}
	envs := make([]string, 0, len(b.Envs))
	for k := range b.Envs {
		envs = append(envs, k)
	}
	sort.Strings(envs)
	for _, env := range envs {
		ca, cb := a.Envs[env], b.Envs[env]
		if ca == nil || cb == nil {
			continue
		}
		if ca.On != cb.On {
			if cb.On {
				add("%s: turned on", env)
			} else {
				add("%s: turned off", env)
			}
		}
		if ca.Off != cb.Off {
			add("%s: off now serves %s", env, cb.Off)
		}
		if serveText(ca.Fallthrough) != serveText(cb.Fallthrough) {
			add("%s: everyone else %s -> %s", env, serveText(ca.Fallthrough), serveText(cb.Fallthrough))
		}
		ra, rb := map[string]flag.Rule{}, map[string]flag.Rule{}
		var order []string
		for _, r := range ca.Rules {
			ra[r.ID] = r
		}
		for _, r := range cb.Rules {
			rb[r.ID] = r
			order = append(order, r.ID)
			old, ok := ra[r.ID]
			switch {
			case !ok:
				add("%s: rule %s added (%s)", env, r.ID, serveText(r.Serve))
			case string(raw(old.Conditions)) != string(raw(r.Conditions)):
				add("%s: rule %s now matches %s", env, r.ID, conditionsText(r.Conditions))
			}
			if ok && serveText(old.Serve) != serveText(r.Serve) {
				add("%s: rule %s %s -> %s", env, r.ID, serveText(old.Serve), serveText(r.Serve))
			}
		}
		for _, r := range ca.Rules {
			if _, ok := rb[r.ID]; !ok {
				add("%s: rule %s removed", env, r.ID)
			}
		}
		var oldOrder []string
		for _, r := range ca.Rules {
			if _, ok := rb[r.ID]; ok {
				oldOrder = append(oldOrder, r.ID)
			}
		}
		var kept []string
		for _, id := range order {
			if _, ok := ra[id]; ok {
				kept = append(kept, id)
			}
		}
		if strings.Join(oldOrder, ",") != strings.Join(kept, ",") {
			add("%s: rules reordered", env)
		}
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func serveText(s flag.Serve) string {
	if s.Variant != "" {
		return s.Variant
	}
	parts := make([]string, 0, len(s.Rollout))
	for _, w := range s.Rollout {
		parts = append(parts, fmt.Sprintf("%s %s%%", w.Variant, flag.Percent(w.Weight)))
	}
	text := strings.Join(parts, " / ")
	if s.By != "" {
		text += " by " + s.By
	}
	return text
}

func conditionsText(cs []flag.Condition) string {
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		not := ""
		if c.Negate {
			not = "not "
		}
		attr := c.Attr
		if c.Op == "in_segment" {
			attr = "user"
		}
		parts = append(parts, fmt.Sprintf("%s %s%s %s", attr, not, strings.ReplaceAll(c.Op, "_", " "), strings.Join(c.Values, ", ")))
	}
	return strings.Join(parts, " and ")
}
