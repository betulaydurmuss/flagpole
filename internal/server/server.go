// Package server hosts the panel and its API, and the API SDKs use to
// fetch, follow and evaluate flags.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/flag"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

// Meta describes the running instance to the panel.
type Meta struct {
	Version  string    `json:"version"`
	Started  time.Time `json:"started"`
	Mode     string    `json:"mode"`
	ReadOnly bool      `json:"read_only"`
}

// Options configure New.
type Options struct {
	Store *store.Store
	Log   *slog.Logger
	// Token, when set, must accompany every panel API request as a bearer
	// token or a token query parameter. SDK routes use SDK keys instead.
	Token string
	// ReadOnly refuses every change from the panel.
	ReadOnly  bool
	Meta      Meta
	Heartbeat time.Duration
	Now       func() time.Time
}

// Server is an http.Handler.
type Server struct {
	opt Options
	st  *store.Store
	mux *http.ServeMux
}

// ActionHeader must be present on every request that changes something.
// A page on another site cannot add it to a form post.
const ActionHeader = "X-Flagpole-Action"

// ActorHeader names who made a change, for the audit log.
const ActorHeader = "X-Flagpole-Actor"

// New wires the routes.
func New(opt Options) *Server {
	if opt.Heartbeat <= 0 {
		opt.Heartbeat = 15 * time.Second
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	opt.Meta.ReadOnly = opt.ReadOnly
	s := &Server{opt: opt, st: opt.Store, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	// The panel.
	s.mux.Handle("GET /api/meta", s.guard(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.opt.Meta) }))
	s.mux.Handle("GET /api/envs", s.guard(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.st.Envs()) }))
	s.mux.Handle("GET /api/flags", s.guard(s.flags))
	s.mux.Handle("POST /api/flags", s.guard(s.action(s.create)))
	s.mux.Handle("GET /api/flags/{key}", s.guard(s.flag))
	s.mux.Handle("PUT /api/flags/{key}", s.guard(s.action(s.update)))
	s.mux.Handle("POST /api/flags/{key}/toggle", s.guard(s.action(s.toggle)))
	s.mux.Handle("POST /api/flags/{key}/archive", s.guard(s.action(s.archive)))
	s.mux.Handle("GET /api/segments", s.guard(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.st.Segments()) }))
	s.mux.Handle("PUT /api/segments/{key}", s.guard(s.action(s.putSegment)))
	s.mux.Handle("GET /api/audit", s.guard(s.audit))
	s.mux.Handle("POST /api/try", s.guard(s.try))
	s.mux.Handle("GET /api/stream", s.guard(s.stream))
	// SDKs.
	s.mux.Handle("GET /sdk/v1/snapshot", s.sdk(s.snapshot))
	s.mux.Handle("GET /sdk/v1/stream", s.sdk(s.sdkStream))
	s.mux.Handle("POST /sdk/v1/evaluate", s.sdk(s.evaluate))
	s.mux.Handle("POST /sdk/v1/usage", s.sdk(s.usage))
	s.mux.Handle("GET /", uiHandler())
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	start := time.Now()
	s.mux.ServeHTTP(w, r)
	if s.opt.Log != nil && !strings.HasSuffix(r.URL.Path, "/stream") {
		s.opt.Log.Debug("http", "method", r.Method, "path", r.URL.Path, "took", time.Since(start))
	}
}

func bearer(r *http.Request) string {
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return v
	}
	return r.URL.Query().Get("token")
}

func (s *Server) guard(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.opt.Token != "" && subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(s.opt.Token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="flagpole"`)
			writeError(w, http.StatusUnauthorized, "missing or wrong token")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r)
	})
}

func (s *Server) action(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.opt.ReadOnly {
			writeError(w, http.StatusForbidden, "the panel is read-only")
			return
		}
		if r.Header.Get(ActionHeader) == "" {
			writeError(w, http.StatusForbidden, "missing "+ActionHeader+" header")
			return
		}
		h(w, r)
	}
}

// sdk checks an SDK key and passes its environment on.
func (s *Server) sdk(h func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env, ok := s.st.EnvBySDKKey(bearer(r))
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="flagpole-sdk"`)
			writeError(w, http.StatusUnauthorized, "missing or unknown SDK key")
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		h(w, r, env.Key)
	})
}

func actor(r *http.Request) string {
	a := strings.TrimSpace(r.Header.Get(ActorHeader))
	if a == "" {
		return "panel"
	}
	if len(a) > 64 {
		a = a[:64]
	}
	return a
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body: "+err.Error())
		return false
	}
	return true
}

func storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	}
}

// Row is a flag as the board lists it.
type Row struct {
	*flag.Flag
	// Usage counts evaluations in the last 24 hours, per environment.
	Usage map[string]int `json:"usage"`
}

func (s *Server) flags(w http.ResponseWriter, r *http.Request) {
	now := s.opt.Now()
	out := []Row{}
	archived := r.URL.Query().Get("archived") == "1"
	for _, f := range s.st.Flags() {
		if f.Archived != archived {
			continue
		}
		out = append(out, Row{Flag: f, Usage: s.st.Usage().Totals(f.Key, now, 24)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var f flag.Flag
	if !decode(w, r, &f) {
		return
	}
	got, err := s.st.CreateFlag(&f, actor(r))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, got)
}

// Detail is a flag with its usage and history.
type Detail struct {
	*flag.Flag
	Hours   map[string][]store.Hour `json:"hours"`
	History []store.Entry           `json:"history"`
}

func (s *Server) flag(w http.ResponseWriter, r *http.Request) {
	f, err := s.st.Flag(r.PathValue("key"))
	if err != nil {
		storeError(w, err)
		return
	}
	d := Detail{Flag: f, Hours: map[string][]store.Hour{}, History: s.st.Audit(f.Key, 50)}
	now := s.opt.Now()
	for _, e := range s.st.Envs() {
		d.Hours[e.Key] = s.st.Usage().Hours(f.Key, e.Key, now, 24)
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Flag    flag.Flag `json:"flag"`
		Version int       `json:"version"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Version == 0 {
		writeError(w, http.StatusBadRequest, "send the version you edited, so a change made meanwhile is not lost")
		return
	}
	got, err := s.st.UpdateFlag(r.PathValue("key"), body.Version, actor(r), func(f *flag.Flag) error {
		f.Name, f.Description, f.Tags = body.Flag.Name, body.Flag.Description, body.Flag.Tags
		f.Variants, f.Envs = body.Flag.Variants, body.Flag.Envs
		return nil
	})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) toggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Env string `json:"env"`
		On  bool   `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	got, err := s.st.Toggle(r.PathValue("key"), body.Env, body.On, actor(r))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Archived bool `json:"archived"`
	}
	if !decode(w, r, &body) {
		return
	}
	got, err := s.st.UpdateFlag(r.PathValue("key"), 0, actor(r), func(f *flag.Flag) error {
		f.Archived = body.Archived
		return nil
	})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) putSegment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Segment flag.Segment `json:"segment"`
		Version int          `json:"version"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Segment.Key = r.PathValue("key")
	got, err := s.st.PutSegment(&body.Segment, body.Version, actor(r))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if err != nil || n <= 0 || n > 1000 {
		n = 100
	}
	writeJSON(w, http.StatusOK, s.st.Audit(r.URL.Query().Get("subject"), n))
}

// try evaluates a flag for a made-up user without counting it, so the
// panel can show what someone would get and why.
func (s *Server) try(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Env  string    `json:"env"`
		Flag string    `json:"flag"`
		User flag.User `json:"user"`
	}
	if !decode(w, r, &body) {
		return
	}
	snap, err := s.st.Snapshot(body.Env)
	if err != nil {
		storeError(w, err)
		return
	}
	f := snap.Flags[body.Flag]
	if f == nil {
		writeError(w, http.StatusNotFound, "no flag "+body.Flag)
		return
	}
	writeJSON(w, http.StatusOK, flag.Evaluate(f, body.Env, body.User, snap.Segments))
}

func (s *Server) snapshot(w http.ResponseWriter, r *http.Request, env string) {
	snap, err := s.st.Snapshot(env)
	if err != nil {
		storeError(w, err)
		return
	}
	tag := `"` + strconv.Itoa(snap.Version) + `"`
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) evaluate(w http.ResponseWriter, r *http.Request, env string) {
	var body struct {
		User  flag.User `json:"user"`
		Flags []string  `json:"flags,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.User.Key == "" {
		writeError(w, http.StatusBadRequest, "the user needs a key")
		return
	}
	res, err := s.st.Evaluate(env, body.User, body.Flags)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// usage takes evaluation counts from SDKs that evaluate on their own.
func (s *Server) usage(w http.ResponseWriter, r *http.Request, env string) {
	var body struct {
		Counts map[string]map[string]int `json:"counts"`
	}
	if !decode(w, r, &body) {
		return
	}
	now := s.opt.Now()
	n := 0
	for f, byVariant := range body.Counts {
		for v, c := range byVariant {
			if c > 0 && c < 1e9 && len(f) <= 64 && len(v) <= 64 {
				s.st.Usage().Count(f, env, v, now, c)
				n += c
			}
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"counted": n})
}

// stream tells the panel about every change.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	s.events(w, r, "")
}

// sdkStream tells an SDK when to fetch a new snapshot.
func (s *Server) sdkStream(w http.ResponseWriter, r *http.Request, env string) {
	s.events(w, r, env)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request, env string) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	changes, cancel := s.st.Subscribe()
	defer cancel()
	if err := sse(w, "hello", map[string]any{"version": s.st.Version(), "env": env}); err != nil {
		return
	}
	fl.Flush()
	beat := time.NewTicker(s.opt.Heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": beat\n\n"); err != nil {
				return
			}
		case c, ok := <-changes:
			if !ok {
				return
			}
			if err := sse(w, "change", c); err != nil {
				return
			}
		}
		fl.Flush()
	}
}

func sse(w http.ResponseWriter, event string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	return err
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
