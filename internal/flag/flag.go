// Package flag defines feature flags and evaluates them for a user: which
// variant they get in an environment, and why.
package flag

import (
	"encoding/json"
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

// Operators.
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
