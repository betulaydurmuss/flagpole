package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/betulaydurmuss/flagpole/internal/demo"
	"github.com/betulaydurmuss/flagpole/internal/logging"
	"github.com/betulaydurmuss/flagpole/internal/server"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

func init() {
	register(command{"serve", "host the panel and the API SDKs fetch flags from", serveCmd})
}

func serveCmd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("serve", stderr, "")
	addr := fs.String("addr", "127.0.0.1:8753", "listen address for the panel and the SDK API")
	listenAny := fs.Bool("listen-any", false, "permit an address other than loopback")
	token := fs.String("token", os.Getenv("FLAGPOLE_TOKEN"), "panel token (default $FLAGPOLE_TOKEN); SDKs use their own keys")
	readOnly := fs.Bool("read-only", false, "show flags but refuse every change from the panel")
	data := fs.String("data", "flagpole-data", "directory for flags.json and audit.jsonl")
	envs := fs.String("envs", "dev,staging,prod", "environments for a new data directory")
	demoMode := fs.Bool("demo", false, "an invented shop's flags, history and traffic, kept in memory")
	logFormat := fs.String("log-format", "text", "log format: text or json")
	logLevel := fs.String("log-level", "info", "log level")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return errUsage
	}
	if err := checkListen(*addr, *listenAny); err != nil {
		return err
	}
	if *listenAny && *token == "" && !*readOnly {
		return errors.New("-listen-any needs -token (or $FLAGPOLE_TOKEN) unless -read-only: the panel changes what users see")
	}
	log, err := logging.New(stderr, *logFormat, *logLevel)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mode := "live"
	var st *store.Store
	if *demoMode {
		if st, err = store.Open("", demo.Envs); err != nil {
			return err
		}
		if err := demo.Load(st, time.Now(), uint64(time.Now().UnixNano())); err != nil { //nolint:gosec // a seed
			return err
		}
		go demo.Traffic(ctx, st, uint64(time.Now().UnixNano())) //nolint:gosec // a seed
		mode = "demo"
	} else if st, err = store.Open(*data, splitList(*envs)); err != nil {
		return err
	}

	srv := &http.Server{
		Handler:           server.New(server.Options{Store: st, Log: log, Token: *token, ReadOnly: *readOnly, Meta: server.Meta{Version: version, Started: time.Now().UTC(), Mode: mode}}),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	link := panelURL(ln.Addr().String(), *token)
	log.Info("panel", "url", link, "flags", len(st.Flags()), "mode", mode)
	fmt.Fprintf(stdout, "panel: %s\n", link)
	for _, e := range st.Envs() {
		fmt.Fprintf(stdout, "sdk key for %-8s %s\n", e.Key+":", e.SDKKey)
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err = <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// checkListen refuses an address outside loopback unless allowed.
func checkListen(addr string, any bool) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", addr, err)
	}
	if any || strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("refusing to listen on %q: use a loopback address or pass -listen-any", addr)
}

func panelURL(addr, token string) string {
	u := url.URL{Scheme: "http", Host: addr, Path: "/"}
	if token != "" {
		u.RawQuery = url.Values{"token": {token}}.Encode()
	}
	return u.String()
}
