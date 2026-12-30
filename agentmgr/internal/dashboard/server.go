// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"context"
	"crypto/tls"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"cloudeng.io/cmdutil/keys/keyscmd"
	"cloudeng.io/logging/ctxlog"
	"cloudeng.io/webapp"
	"cloudeng.io/webapp/webappcmd"
	"cloudeng.io/webapp/websec"
)

//go:embed web/*
var webFS embed.FS

// WebServer serves the dashboard UI, /api/sessions, the /api/events SSE
// stream, reporting the Snapshots given to Publish, and pages of a
// session's contents at /api/sessions/{agent}/{id}/entries.
type WebServer struct {
	mu     sync.RWMutex
	latest Snapshot
	subs   map[chan Snapshot]struct{}
}

// NewWebServer creates a WebServer that reports an empty Snapshot until
// Publish is called.
func NewWebServer() *WebServer {
	return &WebServer{
		latest: Snapshot{GeneratedAt: time.Now()},
		subs:   make(map[chan Snapshot]struct{}),
	}
}

// Publish updates the cached snapshot and notifies all SSE subscribers.
func (s *WebServer) Publish(snap Snapshot) {
	s.mu.Lock()
	s.latest = snap
	for ch := range s.subs {
		select {
		case ch <- snap:
		default:
			// Replace stale buffered snapshot so slow clients get the newest state.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
	s.mu.Unlock()
}

func (s *WebServer) snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.latest
}

func (s *WebServer) subscribe() (chan Snapshot, func()) {
	ch := make(chan Snapshot, 1)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	latest := s.latest
	s.mu.Unlock()
	ch <- latest
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// Handler returns the unprotected HTTP mux for the dashboard UI and API.
func (s *WebServer) Handler() http.Handler {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	fileSrv := http.FileServer(http.FS(sub))

	mux := http.NewServeMux()
	mux.Handle("GET /", fileSrv)
	mux.HandleFunc("GET /api/sessions", s.handleSessions)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/sessions/{agent}/{id}/entries", s.handleEntries)
	return mux
}

func (s *WebServer) handleSessions(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(s.snapshot())
}

func (s *WebServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.subscribe()
	defer unsub()

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case snap := <-ch:
			data, err := json.Marshal(snap)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: sessions\ndata: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// NewSecuredHandler wraps ws.Handler() with websec.NewLocalHost and JWT cookie
// verification configured in cfg.
func NewSecuredHandler(ctx context.Context, ws *WebServer, cfg Config, allowedHosts ...string) (http.Handler, error) {
	return newSecuredHandler(ctx, ws, cfg, allowedHosts)
}

func newSecuredHandler(ctx context.Context, ws *WebServer, cfg Config, allowedHosts []string, extraOpts ...websec.Option) (http.Handler, error) {
	jv := cfg.WebUI.JWTVerification
	if jv == nil {
		return nil, fmt.Errorf("web_ui.jwt_verifier not configured")
	}
	if len(jv.VerificationKeys) == 0 {
		return nil, fmt.Errorf("web_ui.jwt_verifier.jwt_verification_keys must not be empty")
	}
	if jv.Name == "" {
		return nil, fmt.Errorf("web_ui.jwt_verifier.cookie.name must not be empty")
	}

	validator, err := jv.NewCookieValidator(ctx)
	if err != nil {
		return nil, err
	}

	hosts := append([]string{"127.0.0.1", "localhost", "::1"}, allowedHosts...)
	slices.Sort(hosts)
	hosts = slices.Compact(hosts)

	secOpts := []websec.Option{
		websec.WithLogger(ctxlog.Logger(ctx)),
		websec.WithAllowedHosts(hosts...),
		websec.WithJWTCookie(jv.Name, validator),
	}
	secOpts = append(secOpts, extraOpts...)
	return websec.NewLocalHost(ws.Handler(), secOpts...), nil
}

// ServeWeb runs the authenticated local web dashboard server, reporting the
// sessions of sessions, until ctx is cancelled.
func ServeWeb(ctx context.Context, sessions Sessions, cfg Config, listenAddr string, openBrowser bool) error {
	if listenAddr == "" {
		listenAddr = cfg.WebUI.ListenAddress
	}
	if listenAddr == "" {
		listenAddr = "127.0.0.1:8088"
	}
	if err := websec.ValidateLoopbackListen(listenAddr); err != nil {
		return err
	}
	ctx, err := ensureKeysContext(ctx, cfg)
	if err != nil {
		return err
	}

	host, portStr, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return err
	}
	ws := NewWebServer()
	var extraSecOpts []websec.Option
	if port, err := strconv.Atoi(portStr); err == nil && port > 0 {
		extraSecOpts = append(extraSecOpts, websec.WithAllowedPorts(port))
	}
	handler, err := newSecuredHandler(ctx, ws, cfg, []string{host}, extraSecOpts...)
	if err != nil {
		return err
	}
	tlsCfg, err := serverTLSConfig(ctx, cfg, host)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", listenAddr, err)
	}
	defer func() { _ = ln.Close() }()

	actualAddr := ln.Addr().String()
	stopWatch, err := startWatcher(ctx, sessions, ws)
	if err != nil {
		return err
	}
	defer stopWatch()

	srv := &http.Server{
		Addr:              actualAddr,
		Handler:           handler,
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	scheme := "http"
	if tlsCfg != nil {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s/", scheme, actualAddr)
	fmt.Printf("Agent dashboard listening on %s\n", url)
	if openBrowser {
		if err := webapp.OpenLink(url); err != nil {
			ctxlog.Error(ctx, "failed to open browser", "url", url, "error", err)
		}
	}
	return serveListenerAndWait(ctx, srv, ln, tlsCfg)
}

// startWatcher publishes the sessions of sessions to ws, returning once the
// first Snapshot has been published, or ctx is cancelled, and a function
// that stops it.
func startWatcher(ctx context.Context, sessions Sessions, ws *WebServer) (func(), error) {
	watchCtx, watchCancel := context.WithCancel(ctx)
	watchDone := make(chan struct{})
	first := make(chan struct{})
	var once sync.Once
	var watchErr error
	go func() {
		defer close(watchDone)
		defer once.Do(func() { close(first) })
		watchErr = sessions.Watch(watchCtx, func(snap Snapshot) error {
			ws.Publish(snap)
			once.Do(func() { close(first) })
			return nil
		})
		if watchErr != nil {
			ctxlog.Error(ctx, "dashboard watcher stopped", "error", watchErr)
		}
	}()
	stop := func() {
		watchCancel()
		<-watchDone
	}
	<-first
	select {
	case <-watchDone:
		if watchErr != nil {
			return nil, watchErr
		}
	default:
	}
	return stop, nil
}

func serverTLSConfig(ctx context.Context, cfg Config, host string) (*tls.Config, error) {
	tlsOpts := []webappcmd.ServerTLSOption{
		webappcmd.WithServerTLSHosts(host),
		webappcmd.WithServerTLSOrganization("agentmgr-dashboard"),
		webappcmd.WithServerTLSDefaultAlgorithm(webapp.SelfSignedKeyECDSAP256),
	}
	if kfs, ok := keyscmd.ReadWriteKeychainFSFromContext(ctx); ok {
		tlsOpts = append(tlsOpts, webappcmd.WithServerTLSKeychain(kfs))
	}
	tlsCfg, err := cfg.WebUI.TLSCerts.TLSConfig(ctx, tlsOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to configure TLS: %w", err)
	}
	return tlsCfg, nil
}

func serveListenerAndWait(ctx context.Context, srv *http.Server, ln net.Listener, tlsCfg *tls.Config) error {
	errCh := make(chan error, 1)
	go func() {
		if tlsCfg != nil {
			errCh <- srv.ServeTLS(ln, "", "")
		} else {
			errCh <- srv.Serve(ln)
		}
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
		}
		err := <-errCh
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
