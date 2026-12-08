package store

import (
	"sort"
	"sync"
	"time"
)

// Hours of evaluation counts kept.
const keepHours = 48

type usageKey struct {
	flag string
	env  string
	hour int64
}

// Usage counts evaluations per flag, environment, variant and hour.
type Usage struct {
	mu     sync.Mutex
	counts map[usageKey]map[string]int
}

// NewUsage returns empty counts.
func NewUsage() *Usage { return &Usage{counts: map[usageKey]map[string]int{}} }

// Count adds n evaluations that served variant.
func (u *Usage) Count(flagKey, env, variant string, at time.Time, n int) {
	h := at.Unix() / 3600
	k := usageKey{flagKey, env, h}
	u.mu.Lock()
	defer u.mu.Unlock()
	m := u.counts[k]
	if m == nil {
		m = map[string]int{}
		u.counts[k] = m
		// Forget hours past the window now and then.
		if len(u.counts)%256 == 0 {
			for old := range u.counts {
				if old.hour < h-keepHours {
					delete(u.counts, old)
				}
			}
		}
	}
	m[variant] += n
}

// Hour is one hour of a flag's evaluations in an environment.
type Hour struct {
	Start    time.Time      `json:"start"`
	Variants map[string]int `json:"variants"`
	Total    int            `json:"total"`
}

// Hours returns the last n hours up to now for a flag in an environment,
// oldest first, with empty hours included.
func (u *Usage) Hours(flagKey, env string, now time.Time, n int) []Hour {
	end := now.Unix() / 3600
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]Hour, 0, n)
	for h := end - int64(n) + 1; h <= end; h++ {
		hr := Hour{Start: time.Unix(h*3600, 0).UTC(), Variants: map[string]int{}}
		for v, c := range u.counts[usageKey{flagKey, env, h}] {
			hr.Variants[v] = c
			hr.Total += c
		}
		out = append(out, hr)
	}
	return out
}

// Totals sums a flag's evaluations over the last n hours, per environment.
func (u *Usage) Totals(flagKey string, now time.Time, n int) map[string]int {
	start := now.Unix()/3600 - int64(n) + 1
	u.mu.Lock()
	defer u.mu.Unlock()
	out := map[string]int{}
	for k, m := range u.counts {
		if k.flag != flagKey || k.hour < start {
			continue
		}
		for _, c := range m {
			out[k.env] += c
		}
	}
	return out
}

// Quiet lists flags with no evaluations at all in the last n hours, among
// those given: candidates for clean-up.
func (u *Usage) Quiet(flags []string, now time.Time, n int) []string {
	start := now.Unix()/3600 - int64(n) + 1
	seen := map[string]bool{}
	u.mu.Lock()
	for k := range u.counts {
		if k.hour >= start {
			seen[k.flag] = true
		}
	}
	u.mu.Unlock()
	var out []string
	for _, f := range flags {
		if !seen[f] {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}
