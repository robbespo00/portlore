// Package server exposes the engine as a small JSON API and serves the
// dashboard that uses it.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robbespo00/portlore/internal/engine"
	"github.com/robbespo00/portlore/internal/ports"
	"github.com/robbespo00/portlore/internal/store"
)

//go:embed web
var webFiles embed.FS

const (
	snapshotAge = 2 * time.Second
	maxBody     = 16 << 10
	maxName     = 80
	maxNote     = 500
	maxFree     = 20 // ports per request
)

// AppName identifies portlore in health checks.
const AppName = "portlore"

// Health is the body of GET /api/health.
type Health struct {
	App     string `json:"app"`
	Version string `json:"version"`
	PID     int    `json:"pid"`
}

// Engine is what the server needs from the engine package.
type Engine interface {
	Snapshot(ctx context.Context, maxAge time.Duration) (engine.Snapshot, error)
	Port(ctx context.Context, port int) (engine.PortStatus, error)
	NextFree(ctx context.Context, start int) (int, error)
	Icon(id string) (engine.Icon, bool)
	Annotate(id, name, note string) error
	Forget(id string) error
}

type server struct {
	engine  Engine
	version string
}

// New returns the handler for the dashboard and its API. allowedHosts are
// extra names, besides localhost and IP addresses, that it answers to.
func New(e Engine, version string, allowedHosts []string) http.Handler {
	s := &server{engine: e, version: version}
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err) // the directory is embedded at build time
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/snapshot", s.snapshot)
	mux.HandleFunc("GET /api/ports/{port}", s.port)
	mux.HandleFunc("GET /api/free", s.free)
	mux.HandleFunc("GET /api/services/{id}/icon", s.icon)
	mux.HandleFunc("PATCH /api/services/{id}", s.annotate)
	mux.HandleFunc("DELETE /api/services/{id}", s.forget)
	mux.Handle("GET /", http.FileServerFS(web))

	// The dashboard shows paths and command lines, so other websites open in
	// the same browser must not be able to read or change anything.
	sameOrigin := http.NewCrossOriginProtection().Handler(mux)
	return secureHeaders(checkHost(allowedHosts, sameOrigin))
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	reply(w, http.StatusOK, Health{AppName, s.version, os.Getpid()})
}

func (s *server) snapshot(w http.ResponseWriter, r *http.Request) {
	snapshot, err := s.engine.Snapshot(r.Context(), snapshotAge)
	if err != nil {
		fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, snapshot)
}

func (s *server) port(w http.ResponseWriter, r *http.Request) {
	port, ok := parsePort(w, r.PathValue("port"))
	if !ok {
		return
	}
	status, err := s.engine.Port(r.Context(), port)
	if err != nil {
		fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, status)
}

func (s *server) free(w http.ResponseWriter, r *http.Request) {
	from, ok := parsePort(w, r.URL.Query().Get("from"))
	if !ok {
		return
	}
	count := 1
	if text := r.URL.Query().Get("count"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > maxFree {
			replyError(w, http.StatusBadRequest, fmt.Sprintf("count is a number from 1 to %d", maxFree))
			return
		}
		count = n
	}
	found := make([]int, 0, count)
	for next := from; len(found) < count && next <= 65535; {
		port, err := s.engine.NextFree(r.Context(), next)
		if errors.Is(err, ports.ErrNoneFree) && len(found) > 0 {
			break // fewer than asked for, but still an answer
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		found = append(found, port)
		next = port + 1
	}
	reply(w, http.StatusOK, map[string][]int{"ports": found})
}

func (s *server) icon(w http.ResponseWriter, r *http.Request) {
	icon, ok := s.engine.Icon(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	// The bytes come from someone else's server. The sandbox stops an SVG
	// from running scripts if it is opened directly.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("Content-Type", icon.Type)
	w.Header().Set("Cache-Control", "private, max-age=60")
	_, _ = w.Write(icon.Data)
}

func (s *server) annotate(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name, Note string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body); err != nil {
		replyError(w, http.StatusBadRequest, "the request body is not valid JSON")
		return
	}
	name, note := strings.TrimSpace(body.Name), strings.TrimSpace(body.Note)
	if utf8.RuneCountInString(name) > maxName || utf8.RuneCountInString(note) > maxNote {
		replyError(w, http.StatusBadRequest, "the name or note is too long")
		return
	}
	if err := s.engine.Annotate(r.PathValue("id"), name, note); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) forget(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.Forget(r.PathValue("id")); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func parsePort(w http.ResponseWriter, text string) (int, bool) {
	port, err := strconv.Atoi(text)
	if err != nil || port < 1 || port > 65535 {
		replyError(w, http.StatusBadRequest, "ports are numbers from 1 to 65535")
		return 0, false
	}
	return port, true
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func replyError(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case r.Context().Err() != nil: // the browser went away
	case errors.Is(err, store.ErrNotFound), errors.Is(err, ports.ErrNoneFree):
		replyError(w, http.StatusNotFound, err.Error())
	default:
		slog.Error("request failed", "path", r.URL.Path, "err", err)
		replyError(w, http.StatusInternalServerError, err.Error())
	}
}

// checkHost defeats DNS rebinding, where a hostile site points its own domain
// at 127.0.0.1. That needs a domain, so bare IP addresses are fine.
func checkHost(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		ok := host == "localhost" || strings.HasSuffix(host, ".localhost") ||
			net.ParseIP(strings.Trim(host, "[]")) != nil ||
			slices.ContainsFunc(allowed, func(a string) bool { return strings.EqualFold(a, host) })
		if !ok {
			replyError(w, http.StatusForbidden, "unknown host "+strconv.Quote(host)+"; start portlore with --allow-host to accept it")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
