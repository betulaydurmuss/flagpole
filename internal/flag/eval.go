package flag

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// User is who a flag is evaluated for: a stable key and any attributes.
type User struct {
	Key   string         `json:"key"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// Reasons a variant was chosen.
const (
	ReasonOff         = "off"
	ReasonRule        = "rule"
	ReasonFallthrough = "fallthrough"
	ReasonArchived    = "archived"
	ReasonNoEnv       = "unknown_environment"
)

// Result is what a user gets, and why.
type Result struct {
	Flag    string          `json:"flag"`
	Variant string          `json:"variant"`
	Value   json.RawMessage `json:"value"`
	Reason  string          `json:"reason"`
	// Rule is the id of the rule that matched, for ReasonRule.
	Rule string `json:"rule,omitempty"`
	// Bucket is where the user fell in a rollout, out of 100000, or -1
	// when no rollout was involved.
	Bucket  int `json:"bucket"`
	Version int `json:"version"`
}

// Values of an attribute as strings; a list attribute gives several.
func (u User) values(name string) ([]string, bool) {
	if name == "key" {
		return []string{u.Key}, u.Key != ""
	}
	v, ok := u.Attrs[name]
	if !ok || v == nil {
		return nil, false
	}
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			out = append(out, str(e))
		}
		return out, true
	case []string:
		return x, true
	}
	return []string{str(v)}, true
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	case json.Number:
		return x.String()
	}
	return fmt.Sprint(v)
}

// Bucket places a value on a scale of 100000 for a flag. The same flag and
// value always land in the same place, and different flags spread the
// same users differently.
func Bucket(flagKey, value string) int {
	h := sha256.Sum256([]byte(flagKey + "\x00" + value))
	return int(binary.BigEndian.Uint64(h[:8]) % 100000) //nolint:gosec // below 100000
}

// Evaluate decides what u gets from f in env. segments resolves
// in_segment conditions.
func Evaluate(f *Flag, env string, u User, segments map[string]*Segment) Result {
	r := Result{Flag: f.Key, Bucket: -1, Version: f.Version}
	c := f.Envs[env]
	switch {
	case c == nil:
		r.Reason = ReasonNoEnv
		return r.serve(f, f.offVariant())
	case f.Archived:
		r.Reason = ReasonArchived
		return r.serve(f, c.Off)
	case !c.On:
		r.Reason = ReasonOff
		return r.serve(f, c.Off)
	}
	for _, rule := range c.Rules {
		if matchAll(rule.Conditions, u, segments) {
			r.Reason, r.Rule = ReasonRule, rule.ID
			return r.pick(f, rule.Serve, u)
		}
	}
	r.Reason = ReasonFallthrough
	return r.pick(f, c.Fallthrough, u)
}

func (f *Flag) offVariant() string {
	if len(f.Variants) > 0 {
		return f.Variants[0].Name
	}
	return ""
}

func (r Result) pick(f *Flag, s Serve, u User) Result {
	if s.Variant != "" || len(s.Rollout) == 0 {
		return r.serve(f, s.Variant)
	}
	by := u.Key
	if s.By != "" {
		if vs, ok := u.values(s.By); ok && len(vs) > 0 {
			by = vs[0]
		}
	}
	r.Bucket = Bucket(f.Key, by)
	sum := 0
	for _, w := range s.Rollout {
		sum += w.Weight
		if r.Bucket < sum {
			return r.serve(f, w.Variant)
		}
	}
	return r.serve(f, s.Rollout[len(s.Rollout)-1].Variant)
}

func (r Result) serve(f *Flag, name string) Result {
	r.Variant = name
	if v, ok := f.Variant(name); ok {
		r.Value = v.Value
	} else {
		r.Value = json.RawMessage("null")
	}
	return r
}

func matchAll(conds []Condition, u User, segments map[string]*Segment) bool {
	for _, c := range conds {
		if !c.Match(u, segments) {
			return false
		}
	}
	return true
}

// Match tells whether a user meets a condition.
func (c Condition) Match(u User, segments map[string]*Segment) bool {
	m := c.match(u, segments)
	if c.Negate {
		return !m
	}
	return m
}

func (c Condition) match(u User, segments map[string]*Segment) bool {
	if c.Op == "in_segment" {
		for _, key := range c.Values {
			if s := segments[key]; s != nil && s.Contains(u, segments) {
				return true
			}
		}
		return false
	}
	have, ok := u.values(c.Attr)
	if c.Op == "exists" {
		return ok
	}
	if !ok {
		return false
	}
	for _, h := range have {
		for _, want := range c.Values {
			if test(c.Op, h, want) {
				return true
			}
		}
	}
	return false
}

var regexps sync.Map

func test(op, have, want string) bool {
	switch op {
	case "is", "in":
		return have == want
	case "contains":
		return strings.Contains(have, want)
	case "starts_with":
		return strings.HasPrefix(have, want)
	case "ends_with":
		return strings.HasSuffix(have, want)
	case "matches":
		re, ok := regexps.Load(want)
		if !ok {
			compiled, err := regexp.Compile(want)
			if err != nil {
				return false
			}
			re, _ = regexps.LoadOrStore(want, compiled)
		}
		return re.(*regexp.Regexp).MatchString(have)
	case "lt", "lte", "gt", "gte":
		a, err1 := strconv.ParseFloat(have, 64)
		b, err2 := strconv.ParseFloat(want, 64)
		if err1 != nil || err2 != nil {
			return false
		}
		switch op {
		case "lt":
			return a < b
		case "lte":
			return a <= b
		case "gt":
			return a > b
		}
		return a >= b
	case "version_lt", "version_gte":
		a, ok1 := parseVersion(have)
		b, ok2 := parseVersion(want)
		if !ok1 || !ok2 {
			return false
		}
		cmp := compareVersions(a, b)
		if op == "version_lt" {
			return cmp < 0
		}
		return cmp >= 0
	}
	return false
}

// parseVersion reads 1, 1.2 or 1.2.3, with an optional leading v and
// anything after a '-' or '+' ignored.
func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 || s == "" {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n //nolint:gosec // at most three parts, checked above
	}
	return v, true
}

func compareVersions(a, b [3]int) int {
	for i := range a {
		switch {
		case a[i] < b[i]:
			return -1
		case a[i] > b[i]:
			return 1
		}
	}
	return 0
}

// maxDepth stops segments that refer to each other from looping.
const maxDepth = 8

// Contains tells whether a user is in the segment.
func (s *Segment) Contains(u User, segments map[string]*Segment) bool {
	return s.contains(u, segments, 0)
}

func (s *Segment) contains(u User, segments map[string]*Segment, depth int) bool {
	if depth > maxDepth || contains(s.Excluded, u.Key) {
		return false
	}
	if contains(s.Included, u.Key) {
		return true
	}
	for _, rule := range s.Rules {
		all := len(rule) > 0
		for _, c := range rule {
			var ok bool
			if c.Op == "in_segment" {
				for _, key := range c.Values {
					if inner := segments[key]; inner != nil && inner != s && inner.contains(u, segments, depth+1) {
						ok = true
						break
					}
				}
				if c.Negate {
					ok = !ok
				}
			} else {
				ok = c.Match(u, segments)
			}
			if !ok {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}
