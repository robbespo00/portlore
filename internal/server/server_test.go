package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/robbespo00/portlore/internal/engine"
	"github.com/robbespo00/portlore/internal/store"
)

type fake struct{ name, note, forgot string }

func (f *fake) Snapshot(context.Context, time.Duration) (engine.Snapshot, error) {
	return engine.Snapshot{Services: []engine.Service{{ID: "a", Port: 8000, Name: "api"}}}, nil
}
func (f *fake) Port(_ context.Context, p int) (engine.PortStatus, error) {
	return engine.PortStatus{Port: p, Status: "free"}, nil
}
func (f *fake) NextFree(_ context.Context, start int) (int, error) { return start + 1, nil }
func (f *fake) Icon(id string) (engine.Icon, bool) {
	return engine.Icon{Data: []byte("<svg/>"), Type: "image/svg+xml"}, id == "a"
}
func (f *fake) Annotate(id, name, note string) error {
	if id != "a" {
		return store.ErrNotFound
	}
	f.name, f.note = name, note
	return nil
}
func (f *fake) Forget(id string) error { f.forgot = id; return nil }

func call(h http.Handler, method, target, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:7117"+target, strings.NewReader(body))
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			r.Host = headers[i+1]
		} else {
			r.Header.Set(headers[i], headers[i+1])
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRoutes(t *testing.T) {
	f := &fake{}
	h := New(f, "1.2.3", nil)
	tests := []struct {
		method, target, body string
		status               int
		contains             string
	}{
		{"GET", "/", "", 200, "<title>portlore</title>"},
		{"GET", "/app.js", "", 200, ""},
		{"GET", "/manifest.json", "", 200, `"start_url": "/"`},
		{"GET", "/icon-512.png", "", 200, "PNG"},
		{"GET", "/api/health", "", 200, `"version":"1.2.3","pid":`},
		{"GET", "/api/snapshot", "", 200, `"port":8000`},
		{"GET", "/api/ports/3000", "", 200, `"status":"free"`},
		{"GET", "/api/ports/70000", "", 400, "1 to 65535"},
		{"GET", "/api/free?from=8000", "", 200, `{"ports":[8001]}`},
		{"GET", "/api/free?from=8000&count=3", "", 200, `{"ports":[8001,8003,8005]}`},
		{"GET", "/api/free?from=8000&count=99", "", 400, "1 to 20"},
		{"GET", "/api/free", "", 400, ""},
		{"GET", "/api/services/a/icon", "", 200, "<svg/>"},
		{"GET", "/api/services/b/icon", "", 404, ""},
		{"PATCH", "/api/services/a", `{"name":" Billing ","note":"hi"}`, 204, ""},
		{"PATCH", "/api/services/b", `{}`, 404, "not found"},
		{"PATCH", "/api/services/a", `nope`, 400, ""},
		{"PATCH", "/api/services/a", `{"name":"` + strings.Repeat("x", 81) + `"}`, 400, "too long"},
		{"DELETE", "/api/services/a", "", 204, ""},
	}
	for _, tt := range tests {
		w := call(h, tt.method, tt.target, tt.body)
		if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.contains) {
			t.Errorf("%s %s = %d %.200s", tt.method, tt.target, w.Code, w.Body)
		}
	}
	if f.name != "Billing" || f.note != "hi" || f.forgot != "a" {
		t.Errorf("engine saw %+v", f)
	}
}

func TestHostileSitesAreRejected(t *testing.T) {
	f := &fake{}
	h := New(f, "", []string{"mac.tail1234.ts.net"})
	for host, want := range map[string]int{
		"localhost:7117":           200,
		"127.0.0.1:7117":           200,
		"[::1]:7117":               200,
		"100.101.102.103:7117":     200,
		"mac.tail1234.ts.net:7117": 200,
		"evil.example:7117":        403,
		"localhost.evil.example":   403,
	} {
		if w := call(h, "GET", "/api/snapshot", "", "Host", host); w.Code != want {
			t.Errorf("Host %s = %d, want %d", host, w.Code, want)
		}
	}
	w := call(h, "DELETE", "/api/services/a", "", "Origin", "http://localhost:3000", "Sec-Fetch-Site", "same-site")
	if w.Code != http.StatusForbidden || f.forgot != "" {
		t.Errorf("cross-origin delete = %d", w.Code)
	}
}
