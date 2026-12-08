// Package flag defines feature flags and evaluates them for a user: which
// variant they get in an environment, and why.
package flag

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Kinds of flag, by the type of their values.
const (
	Bool   = "bool"
	String = "string"
	Number = "number"
	JSON   = "json"
)

// Flag is a feature flag: its variants, and how each environment serves
// them.
type Flag struct {
	Key         string             `json:"key"`
	Name        string             `json:"name,omitempty"`
	Description string             `json:"description,omitempty"`
	Kind        string             `json:"kind"`
	Variants    []Variant          `json:"variants"`
	Tags        []string           `json:"tags,omitempty"`
	Archived    bool               `json:"archived,omitempty"`
	Envs        map[string]*Config `json:"envs"`
	Version     int                `json:"version"`
	Created     time.Time          `json:"created,omitzero"`
	Updated     time.Time          `json:"updated,omitzero"`
}

// Variant is one value a flag can take.
type Variant struct {
	Name        string          `json:"name"`
	Value       json.RawMessage `json:"value"`
	Description string          `json:"description,omitempty"`
}

// Config is how a flag behaves in one environment.
type Config struct {
	On bool `json:"on"`
	// Off is the variant served while the flag is off.
	Off string `json:"off"`
	// Rules are tried in order; the first that matches decides.
	Rules []Rule `json:"rules,omitempty"`
	// Fallthrough decides for everyone no rule matched.
	Fallthrough Serve `json:"fallthrough"`
}

// Rule serves a variant, or a rollout, to the users its conditions match.
type Rule struct {
	ID          string      `json:"id"`
	Description string      `json:"description,omitempty"`
	Conditions  []Condition `json:"conditions"`
	Serve       Serve       `json:"serve"`
}

// Condition tests one attribute of the user. Values are compared as
// strings, as numbers for the ordering operators, and as dotted versions
// for the version ones. A condition with several values matches if any
// value does, or for the negative operators, if none does.
type Condition struct {
	Attr   string   `json:"attr"`
	Op     string   `json:"op"`
	Values []string `json:"values"`
	Negate bool     `json:"negate,omitempty"`
}

// Serve is either one variant or a percentage rollout over several.
type Serve struct {
	Variant string   `json:"variant,omitempty"`
	Rollout []Weight `json:"rollout,omitempty"`
	// By names the attribute users are bucketed by; their key when empty.
	By string `json:"by,omitempty"`
}

// Weight is a variant's share of a rollout, in thousandths of a percent
// (100000 is everyone).
type Weight struct {
	Variant string `json:"variant"`
	Weight  int    `json:"weight"`
}

// Ops are the operators a condition can use.
var Ops = []string{"is", "in", "contains", "starts_with", "ends_with", "matches", "lt", "lte", "gt", "gte", "version_lt", "version_gte", "exists", "in_segment"}

// Segment is a named group of users: listed keys, plus anyone the
// conditions of one of its rules all match, minus the excluded keys.
type Segment struct {
	Key         string   `json:"key"`
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	Included    []string `json:"included,omitempty"`
	Excluded    []string `json:"excluded,omitempty"`
	// Rules: a user who matches every condition of any one rule is in.
	Rules   [][]Condition `json:"rules,omitempty"`
	Version int           `json:"version"`
	Updated time.Time     `json:"updated,omitzero"`
}

var reKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidKey tells whether a key may name a flag, segment or environment.
func ValidKey(k string) bool { return reKey.MatchString(k) }

// Variant returns the variant with a name.
func (f *Flag) Variant(name string) (Variant, bool) {
	for _, v := range f.Variants {
		if v.Name == name {
			return v, true
		}
	}
	return Variant{}, false
}

// Validate checks a flag against the environments that exist.
func (f *Flag) Validate(envs []string, segments map[string]*Segment) error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if !ValidKey(f.Key) {
		bad("key %q: lower-case letters, digits, '.', '_' and '-', up to 64", f.Key)
	}
	switch f.Kind {
	case Bool, String, Number, JSON:
	default:
		bad("kind %q: want bool, string, number or json", f.Kind)
	}
	if len(f.Variants) < 2 {
		bad("a flag needs at least two variants")
	}
	names := map[string]bool{}
	for i, v := range f.Variants {
		if v.Name == "" || names[v.Name] {
			bad("variants[%d]: name %q empty or used twice", i, v.Name)
		}
		names[v.Name] = true
		if err := checkValue(f.Kind, v.Value); err != nil {
			bad("variant %s: %v", v.Name, err)
		}
	}
	for env := range f.Envs {
		if !contains(envs, env) {
			bad("environment %q does not exist", env)
		}
	}
	for _, env := range envs {
		c := f.Envs[env]
		if c == nil {
			bad("environment %s: no configuration", env)
			continue
		}
		if !names[c.Off] {
			bad("%s: off variant %q is not a variant", env, c.Off)
		}
		if err := c.Fallthrough.check(names); err != nil {
			bad("%s fallthrough: %v", env, err)
		}
		ids := map[string]bool{}
		for i, r := range c.Rules {
			if r.ID == "" || ids[r.ID] {
				bad("%s rule %d: id %q empty or used twice", env, i+1, r.ID)
			}
			ids[r.ID] = true
			if len(r.Conditions) == 0 {
				bad("%s rule %s: no conditions; use the fallthrough for everyone", env, r.ID)
			}
			for _, c := range r.Conditions {
				if err := c.check(segments); err != nil {
					bad("%s rule %s: %v", env, r.ID, err)
				}
			}
			if err := r.Serve.check(names); err != nil {
				bad("%s rule %s: %v", env, r.ID, err)
			}
		}
	}
	return errors.Join(errs...)
}

func checkValue(kind string, raw json.RawMessage) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return fmt.Errorf("value is not JSON: %w", err)
	}
	ok := true
	switch kind {
	case Bool:
		_, ok = v.(bool)
	case String:
		_, ok = v.(string)
	case Number:
		_, ok = v.(float64)
	}
	if !ok {
		return fmt.Errorf("value %s is not a %s", raw, kind)
	}
	return nil
}

func (s Serve) check(names map[string]bool) error {
	switch {
	case s.Variant != "" && len(s.Rollout) > 0:
		return errors.New("serve a variant or a rollout, not both")
	case s.Variant != "":
		if !names[s.Variant] {
			return fmt.Errorf("variant %q does not exist", s.Variant)
		}
		return nil
	case len(s.Rollout) == 0:
		return errors.New("serve nothing")
	}
	total := 0
	for _, w := range s.Rollout {
		if !names[w.Variant] {
			return fmt.Errorf("rollout variant %q does not exist", w.Variant)
		}
		if w.Weight < 0 {
			return fmt.Errorf("rollout weight %d is negative", w.Weight)
		}
		total += w.Weight
	}
	if total != 100000 {
		return fmt.Errorf("rollout weights add up to %s%%, not 100%%", Percent(total))
	}
	return nil
}

func (c Condition) check(segments map[string]*Segment) error {
	if !contains(Ops, c.Op) {
		return fmt.Errorf("operator %q: want one of %s", c.Op, strings.Join(Ops, ", "))
	}
	if c.Attr == "" && c.Op != "in_segment" {
		return errors.New("a condition needs an attribute")
	}
	if len(c.Values) == 0 && c.Op != "exists" {
		return fmt.Errorf("%s %s: no values", c.Attr, c.Op)
	}
	for _, v := range c.Values {
		switch c.Op {
		case "matches":
			if _, err := regexp.Compile(v); err != nil {
				return fmt.Errorf("%q is not a regular expression", v)
			}
		case "lt", "lte", "gt", "gte":
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return fmt.Errorf("%s %s %q: not a number", c.Attr, c.Op, v)
			}
		case "version_lt", "version_gte":
			if _, ok := parseVersion(v); !ok {
				return fmt.Errorf("%q is not a version like 1.2.3", v)
			}
		case "in_segment":
			if segments != nil && segments[v] == nil {
				return fmt.Errorf("segment %q does not exist", v)
			}
		}
	}
	return nil
}

// Percent writes a weight as a percentage.
func Percent(w int) string {
	s := strconv.FormatFloat(float64(w)/1000, 'f', 3, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
