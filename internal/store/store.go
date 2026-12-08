// Package store keeps flags, segments and environments in a JSON file,
// records every change in an audit log, counts evaluations, and tells
// subscribers when something changes.
package store

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
)

// Errors.
var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
	ErrConflict = errors.New("changed by someone else since it was read")
)

// Env is an environment, with the key its SDKs use.
type Env struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	SDKKey string `json:"sdk_key"`
}

type state struct {
	Envs     []Env                    `json:"envs"`
	Flags    map[string]*flag.Flag    `json:"flags"`
	Segments map[string]*flag.Segment `json:"segments"`
	Version  int                      `json:"version"`
}

// Change tells subscribers what changed.
type Change struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"` // flag or segment
	Key     string `json:"key"`
}

// Store is safe for concurrent use.
type Store struct {
	dir   string
	now   func() time.Time
	mu    sync.RWMutex
	st    state
	audit []Entry
	seq   int
	subs  map[chan Change]struct{}
	usage *Usage
}

// Open reads the store in dir, or starts one with the given environments
// if dir has none yet. An empty dir keeps everything in memory.
func Open(dir string, envs []string) (*Store, error) {
	s := &Store{dir: dir, now: time.Now, subs: map[chan Change]struct{}{}, usage: NewUsage()}
	s.st = state{Flags: map[string]*flag.Flag{}, Segments: map[string]*flag.Segment{}}
	if dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
		b, err := os.ReadFile(filepath.Join(dir, "flags.json")) //nolint:gosec // the data directory the user chose
		switch {
		case err == nil:
			if err := json.Unmarshal(b, &s.st); err != nil {
				return nil, fmt.Errorf("flags.json: %w", err)
			}
			if s.st.Flags == nil {
				s.st.Flags = map[string]*flag.Flag{}
			}
			if s.st.Segments == nil {
				s.st.Segments = map[string]*flag.Segment{}
			}
			if err := s.loadAudit(); err != nil {
				return nil, err
			}
			return s, nil
		case !errors.Is(err, os.ErrNotExist):
			return nil, err
		}
	}
	for _, e := range envs {
		if !flag.ValidKey(e) {
			return nil, fmt.Errorf("environment %q: not a valid key", e)
		}
		s.st.Envs = append(s.st.Envs, Env{Key: e, Name: e, SDKKey: newSDKKey(e)})
	}
	if len(s.st.Envs) == 0 {
		return nil, errors.New("at least one environment is needed")
	}
	return s, s.save()
}

func newSDKKey(env string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "sdk-" + env + "-" + hex.EncodeToString(b[:])
}

// save writes the state; the caller holds the lock or owns the store.
func (s *Store) save() error {
	if s.dir == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".flags-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(s.dir, "flags.json"))
}

func (s *Store) loadAudit() error {
	f, err := os.Open(filepath.Join(s.dir, "audit.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			s.audit = append(s.audit, e)
			s.seq = max(s.seq, e.ID)
		}
	}
	return sc.Err()
}

// SetClock replaces the clock, for tests and the demo.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func clone[T any](v T) T {
	b, _ := json.Marshal(v)
	var out T
	_ = json.Unmarshal(b, &out)
	return out
}

// Envs lists the environments in order.
func (s *Store) Envs() []Env {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Env(nil), s.st.Envs...)
}

func (s *Store) envKeys() []string {
	out := make([]string, len(s.st.Envs))
	for i, e := range s.st.Envs {
		out[i] = e.Key
	}
	return out
}

// EnvBySDKKey finds the environment an SDK key belongs to.
func (s *Store) EnvBySDKKey(key string) (Env, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.st.Envs {
		if key != "" && e.SDKKey == key {
			return e, true
		}
	}
	return Env{}, false
}

// Version counts every change made to the store.
func (s *Store) Version() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.st.Version
}

// Flags returns copies of every flag, by key.
func (s *Store) Flags() []*flag.Flag {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*flag.Flag, 0, len(s.st.Flags))
	for _, f := range s.st.Flags {
		out = append(out, clone(f))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Flag returns a copy of one flag.
func (s *Store) Flag(key string) (*flag.Flag, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f, ok := s.st.Flags[key]
	if !ok {
		return nil, ErrNotFound
	}
	return clone(f), nil
}

// Segments returns copies of every segment, by key.
func (s *Store) Segments() []*flag.Segment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*flag.Segment, 0, len(s.st.Segments))
	for _, seg := range s.st.Segments {
		out = append(out, clone(seg))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// CreateFlag adds a flag. Environments it leaves out get a configuration
// that is off and serves its first variant.
func (s *Store) CreateFlag(f *flag.Flag, actor string) (*flag.Flag, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.st.Flags[f.Key]; ok {
		return nil, ErrExists
	}
	f = clone(f)
	if f.Envs == nil {
		f.Envs = map[string]*flag.Config{}
	}
	for _, e := range s.st.Envs {
		if f.Envs[e.Key] == nil && len(f.Variants) > 0 {
			first := f.Variants[0].Name
			f.Envs[e.Key] = &flag.Config{Off: first, Fallthrough: flag.Serve{Variant: first}}
		}
	}
	if err := f.Validate(s.envKeys(), s.st.Segments); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	f.Version, f.Created, f.Updated = 1, now, now
	s.st.Flags[f.Key] = f
	s.st.Version++
	if err := s.save(); err != nil {
		delete(s.st.Flags, f.Key)
		return nil, err
	}
	s.record(Entry{Actor: actor, Action: "created", Flag: f.Key, Summary: []string{"created with " + variantNames(f)}, After: raw(f)})
	s.publish(Change{Version: s.st.Version, Kind: "flag", Key: f.Key})
	return clone(f), nil
}

// UpdateFlag changes a flag. version is the version the caller read; a
// different current version is a conflict. edit may change anything but
// the key; the result must still be valid.
func (s *Store) UpdateFlag(key string, version int, actor string, edit func(*flag.Flag) error) (*flag.Flag, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.st.Flags[key]
	if !ok {
		return nil, ErrNotFound
	}
	if version != 0 && version != cur.Version {
		return nil, ErrConflict
	}
	next := clone(cur)
	if err := edit(next); err != nil {
		return nil, err
	}
	next.Key, next.Version, next.Created = cur.Key, cur.Version, cur.Created
	if err := next.Validate(s.envKeys(), s.st.Segments); err != nil {
		return nil, err
	}
	changes := Describe(cur, next)
	if len(changes) == 0 {
		return clone(cur), nil
	}
	next.Version++
	next.Updated = s.now().UTC()
	s.st.Flags[key] = next
	s.st.Version++
	if err := s.save(); err != nil {
		s.st.Flags[key] = cur
		s.st.Version--
		return nil, err
	}
	action := "updated"
	if len(changes) == 1 && (strings.HasSuffix(changes[0], ": turned on") || strings.HasSuffix(changes[0], ": turned off")) {
		action = "toggled"
	}
	s.record(Entry{Actor: actor, Action: action, Flag: key, Env: changedEnv(cur, next), Summary: changes, Before: raw(cur), After: raw(next)})
	s.publish(Change{Version: s.st.Version, Kind: "flag", Key: key})
	return clone(next), nil
}

// Toggle turns a flag on or off in one environment.
func (s *Store) Toggle(key, env string, on bool, actor string) (*flag.Flag, error) {
	return s.UpdateFlag(key, 0, actor, func(f *flag.Flag) error {
		c := f.Envs[env]
		if c == nil {
			return fmt.Errorf("environment %q: %w", env, ErrNotFound)
		}
		c.On = on
		return nil
	})
}

// PutSegment creates or replaces a segment. version 0 creates; otherwise
// it must match the current version.
func (s *Store) PutSegment(seg *flag.Segment, version int, actor string) (*flag.Segment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !flag.ValidKey(seg.Key) {
		return nil, fmt.Errorf("segment key %q: not a valid key", seg.Key)
	}
	cur := s.st.Segments[seg.Key]
	switch {
	case cur == nil && version != 0:
		return nil, ErrNotFound
	case cur != nil && version == 0:
		return nil, ErrExists
	case cur != nil && version != cur.Version:
		return nil, ErrConflict
	}
	next := clone(seg)
	probe := map[string]*flag.Segment{}
	for k, v := range s.st.Segments {
		probe[k] = v
	}
	probe[next.Key] = next
	for _, rule := range next.Rules {
		for _, c := range rule {
			f := flag.Flag{Key: "probe", Kind: flag.Bool, Variants: []flag.Variant{{Name: "a", Value: json.RawMessage("true")}, {Name: "b", Value: json.RawMessage("false")}},
				Envs: map[string]*flag.Config{"x": {Off: "a", Fallthrough: flag.Serve{Variant: "a"}, Rules: []flag.Rule{{ID: "r", Conditions: []flag.Condition{c}, Serve: flag.Serve{Variant: "a"}}}}}}
			if err := f.Validate([]string{"x"}, probe); err != nil {
				return nil, fmt.Errorf("segment %s: %w", next.Key, err)
			}
		}
	}
	next.Version = 1
	summary := []string{"created"}
	if cur != nil {
		next.Version = cur.Version + 1
		summary = []string{fmt.Sprintf("now %d listed, %d left out and %d rules", len(next.Included), len(next.Excluded), len(next.Rules))}
	}
	next.Updated = s.now().UTC()
	s.st.Segments[next.Key] = next
	s.st.Version++
	if err := s.save(); err != nil {
		return nil, err
	}
	s.record(Entry{Actor: actor, Action: "segment", Segment: next.Key, Summary: summary, After: raw(next)})
	s.publish(Change{Version: s.st.Version, Kind: "segment", Key: next.Key})
	return clone(next), nil
}

// Snapshot is everything an SDK needs to evaluate flags for one
// environment on its own.
type Snapshot struct {
	Env      string                   `json:"env"`
	Version  int                      `json:"version"`
	Flags    map[string]*flag.Flag    `json:"flags"`
	Segments map[string]*flag.Segment `json:"segments"`
}

// Snapshot returns the flags as one environment sees them: only that
// environment's configuration is kept.
func (s *Store) Snapshot(env string) (Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	found := false
	for _, e := range s.st.Envs {
		found = found || e.Key == env
	}
	if !found {
		return Snapshot{}, ErrNotFound
	}
	snap := Snapshot{Env: env, Version: s.st.Version, Flags: map[string]*flag.Flag{}, Segments: clone(s.st.Segments)}
	for k, f := range s.st.Flags {
		c := clone(f)
		c.Envs = map[string]*flag.Config{env: c.Envs[env]}
		snap.Flags[k] = c
	}
	return snap, nil
}

// Evaluate decides flags for a user in an environment and counts the
// results. With no keys it evaluates every flag that is not archived.
func (s *Store) Evaluate(env string, u flag.User, keys []string) (map[string]flag.Result, error) {
	s.mu.RLock()
	found := false
	for _, e := range s.st.Envs {
		found = found || e.Key == env
	}
	if !found {
		s.mu.RUnlock()
		return nil, ErrNotFound
	}
	if len(keys) == 0 {
		for k, f := range s.st.Flags {
			if !f.Archived {
				keys = append(keys, k)
			}
		}
	}
	out := make(map[string]flag.Result, len(keys))
	for _, k := range keys {
		f, ok := s.st.Flags[k]
		if !ok {
			continue
		}
		out[k] = flag.Evaluate(f, env, u, s.st.Segments)
	}
	s.mu.RUnlock()
	now := s.now()
	for k, r := range out {
		s.usage.Count(k, env, r.Variant, now, 1)
	}
	return out, nil
}

// Usage gives the evaluation counts.
func (s *Store) Usage() *Usage { return s.usage }

// Subscribe returns a channel of changes and a function to stop them.
func (s *Store) Subscribe() (<-chan Change, func()) {
	ch := make(chan Change, 32)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
	}
}

// publish is called with the lock held.
func (s *Store) publish(c Change) {
	for ch := range s.subs {
		select {
		case ch <- c:
		default:
		}
	}
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func variantNames(f *flag.Flag) string {
	names := ""
	for i, v := range f.Variants {
		if i > 0 {
			names += ", "
		}
		names += v.Name
	}
	return "variants " + names
}
