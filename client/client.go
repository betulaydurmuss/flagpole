// Package client evaluates flagpole flags inside a Go program. It fetches
// the flags of one environment, keeps them current over a server-sent
// event stream, answers from memory without a round trip, and reports
// how often each variant was served.
//
//	c, err := client.New(ctx, "http://127.0.0.1:8753", os.Getenv("FLAGPOLE_SDK_KEY"))
//	if err != nil { ... }
//	defer c.Close()
//	if c.Bool("new-checkout", client.User{Key: userID}, false) { ... }
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
)

// User is who flags are evaluated for.
type User = flag.User

// Result is what a user got, and why.
type Result = flag.Result

// Options tune a client.
type Options struct {
	HTTP *http.Client
	// Report is how often usage counts are sent; 0 means every 30
	// seconds, a negative value never.
	Report time.Duration
	// Retry is how long to wait before reconnecting a broken stream.
	Retry time.Duration
}

type snapshot struct {
	Env      string                   `json:"env"`
	Version  int                      `json:"version"`
	Flags    map[string]*flag.Flag    `json:"flags"`
	Segments map[string]*flag.Segment `json:"segments"`
}

// Client is safe for concurrent use.
type Client struct {
	base   string
	key    string
	opt    Options
	mu     sync.RWMutex
	snap   snapshot
	counts map[string]map[string]int
	cmu    sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	close  sync.Once
}

// New fetches the flags and starts following changes. It fails if the
// first fetch does.
func New(ctx context.Context, baseURL, sdkKey string, opts ...Options) (*Client, error) {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.HTTP == nil {
		opt.HTTP = &http.Client{Timeout: 10 * time.Second}
	}
	if opt.Report == 0 {
		opt.Report = 30 * time.Second
	}
	if opt.Retry <= 0 {
		opt.Retry = 3 * time.Second
	}
	c := &Client{base: strings.TrimSuffix(baseURL, "/"), key: sdkKey, opt: opt, counts: map[string]map[string]int{}, done: make(chan struct{})}
	if err := c.fetch(ctx); err != nil {
		return nil, err
	}
	bg, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	go c.run(bg)
	return c, nil
}

// Close stops following changes and sends the last usage counts.
func (c *Client) Close() {
	c.close.Do(func() {
		c.cancel()
		<-c.done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.report(ctx)
	})
}

// Version is the version of the flags in hand.
func (c *Client) Version() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snap.Version
}

func (c *Client) request(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *Client) fetch(ctx context.Context) error {
	req, err := c.request(ctx, http.MethodGet, "/sdk/v1/snapshot", nil)
	if err != nil {
		return err
	}
	c.mu.RLock()
	if c.snap.Version > 0 {
		req.Header.Set("If-None-Match", fmt.Sprintf(`"%d"`, c.snap.Version))
	}
	c.mu.RUnlock()
	resp, err := c.opt.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil
	case http.StatusOK:
	default:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("flagpole: snapshot: %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var snap snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return fmt.Errorf("flagpole: snapshot: %w", err)
	}
	c.mu.Lock()
	if snap.Version >= c.snap.Version {
		c.snap = snap
	}
	c.mu.Unlock()
	return nil
}

// run follows the stream and reports usage until the client is closed.
func (c *Client) run(ctx context.Context) {
	defer close(c.done)
	if c.opt.Report > 0 {
		go func() {
			t := time.NewTicker(c.opt.Report)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					_ = c.report(ctx)
				}
			}
		}()
	}
	for ctx.Err() == nil {
		_ = c.follow(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(c.opt.Retry):
			// Catch up on anything missed while the stream was down.
			_ = c.fetch(ctx)
		}
	}
}

func (c *Client) follow(ctx context.Context) error {
	req, err := c.request(ctx, http.MethodGet, "/sdk/v1/stream", nil)
	if err != nil {
		return err
	}
	stream := &http.Client{Transport: c.opt.HTTP.Transport}
	resp, err := stream.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("flagpole: stream: " + resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	event := ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && (event == "change" || event == "hello"):
			// hello carries the version at connect time, which catches a
			// change made before the stream was up.
			var ch struct {
				Version int `json:"version"`
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ch) == nil && ch.Version > c.Version() {
				_ = c.fetch(ctx)
			}
		case line == "":
			event = ""
		}
	}
	return sc.Err()
}

func (c *Client) report(ctx context.Context) error {
	c.cmu.Lock()
	if len(c.counts) == 0 {
		c.cmu.Unlock()
		return nil
	}
	counts := c.counts
	c.counts = map[string]map[string]int{}
	c.cmu.Unlock()
	b, _ := json.Marshal(map[string]any{"counts": counts})
	req, err := c.request(ctx, http.MethodPost, "/sdk/v1/usage", bytes.NewReader(b))
	if err != nil {
		return err
	}
	resp, err := c.opt.HTTP.Do(req)
	if err != nil {
		// Keep the counts for the next try.
		c.cmu.Lock()
		for f, m := range counts {
			for v, n := range m {
				c.add(f, v, n)
			}
		}
		c.cmu.Unlock()
		return err
	}
	_ = resp.Body.Close()
	return nil
}

// add is called with cmu held.
func (c *Client) add(flagKey, variant string, n int) {
	m := c.counts[flagKey]
	if m == nil {
		m = map[string]int{}
		c.counts[flagKey] = m
	}
	m[variant] += n
}

// Evaluate decides a flag for a user. A flag the client does not know
// gives a result with an empty variant and reason "unknown_flag".
func (c *Client) Evaluate(key string, u User) Result {
	c.mu.RLock()
	f := c.snap.Flags[key]
	segs := c.snap.Segments
	env := c.snap.Env
	c.mu.RUnlock()
	if f == nil {
		return Result{Flag: key, Reason: "unknown_flag", Bucket: -1, Value: json.RawMessage("null")}
	}
	r := flag.Evaluate(f, env, u, segs)
	c.cmu.Lock()
	c.add(key, r.Variant, 1)
	c.cmu.Unlock()
	return r
}

// Bool returns a bool flag's value, or def if the flag is unknown or not
// a bool.
func (c *Client) Bool(key string, u User, def bool) bool {
	var v bool
	if !decode(c.Evaluate(key, u).Value, &v) {
		return def
	}
	return v
}

// String returns a string flag's value, or def.
func (c *Client) String(key string, u User, def string) string {
	var v string
	if !decode(c.Evaluate(key, u).Value, &v) {
		return def
	}
	return v
}

// Number returns a number flag's value, or def.
func (c *Client) Number(key string, u User, def float64) float64 {
	var v float64
	if !decode(c.Evaluate(key, u).Value, &v) {
		return def
	}
	return v
}

// JSON decodes a flag's value into v and tells whether it could.
func (c *Client) JSON(key string, u User, v any) bool {
	return decode(c.Evaluate(key, u).Value, v)
}

// decode reads a value; null, which an unknown flag gives, does not count.
func decode(raw json.RawMessage, v any) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	return json.Unmarshal(raw, v) == nil
}
