package scan

import (
	"context"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// A trimmed macOS capture: uvicorn with a reloader (two processes on one
// socket), vite started through npm, and AirPlay on port 5000.
const (
	lsofListen = "p410\nLada\nf9\nn*:5000\nf10\nn*:5000\n" +
		"p900\nLada\nf3\nn127.0.0.1:8000\n" +
		"p901\nLada\nf3\nn127.0.0.1:8000\n" +
		"p722\nLada\nf20\nn[::1]:5173\nf21\nn127.0.0.1:24678\n"
	psFull = `    1     0 12-03:04:05 /sbin/launchd
  410     1 12-03:00:00 /System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter
  600   599    05:00:00 -zsh
  700   600       10:30 npm run dev
  710   700       10:29 sh -c vite --port 5173
  722   710       10:29 node /Users/ada/dev/shop/node_modules/.bin/vite --port 5173
  900   600       02:00 /opt/py/Python /Users/ada/dev/api/.venv/bin/uvicorn main:app --reload
  901   900       01:59 /opt/py/Python -c from multiprocessing.spawn import spawn_main
`
	psComm = "  410 /System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter\n  722 node\n"
	cwds   = "p410\nfcwd\nn/\np700\nfcwd\nn/Users/ada/dev/shop\np722\nfcwd\nn/Users/ada/dev/shop\np900\nfcwd\nn/Users/ada/dev/api\n"
)

func fakeRunner(_ context.Context, name string, args ...string) ([]byte, error) {
	switch joined := strings.Join(args, " "); {
	case name == "lsof" && strings.Contains(joined, "LISTEN"):
		return []byte(lsofListen), nil
	case name == "lsof":
		return []byte(cwds), nil
	case strings.Contains(joined, "comm="):
		return []byte(psComm), nil
	default:
		return []byte(psFull), nil
	}
}

func TestScan(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	s := &Scanner{Run: fakeRunner, Now: func() time.Time { return now }}
	got, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("got %d listeners, want 4: %+v", len(got), got)
	}

	airplay, vite, api := got[0], got[1], got[2]
	if airplay.Port != 5000 || !strings.HasPrefix(airplay.Exe, "/System/") {
		t.Errorf("airplay = %+v", airplay)
	}
	if vite.StartCommand != "npm run dev" || vite.StartDir != "/Users/ada/dev/shop" {
		t.Errorf("vite should be credited to npm, got %q in %q", vite.StartCommand, vite.StartDir)
	}
	if want := now.Add(-(10*time.Minute + 29*time.Second)); !vite.StartedAt.Equal(want) {
		t.Errorf("vite started at %v, want %v", vite.StartedAt, want)
	}
	if api.PID != 900 {
		t.Errorf("reloader child should collapse into its parent, got pid %d", api.PID)
	}
	if want := "./.venv/bin/uvicorn main:app --reload"; api.StartCommand != want {
		t.Errorf("api command = %q, want %q", api.StartCommand, want)
	}
}

func TestParseElapsed(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"00:07":       7 * time.Second,
		"10:30":       10*time.Minute + 30*time.Second,
		"02:00:01":    2*time.Hour + time.Second,
		"12-03:04:05": 12*24*time.Hour + 3*time.Hour + 4*time.Minute + 5*time.Second,
		"garbage":     0,
	} {
		if got := parseElapsed(in); got != want {
			t.Errorf("parseElapsed(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestCollapseSiblings(t *testing.T) {
	procs := map[int]proc{
		10: {pid: 10, ppid: 1, command: "supervisor"},
		11: {pid: 11, ppid: 10, command: "worker"},
		12: {pid: 12, ppid: 10, command: "worker"},
		20: {pid: 20, ppid: 1, command: "other"},
	}
	got := collapse([]socket{{pid: 12, port: 80}, {pid: 11, port: 80}, {pid: 20, port: 80}}, procs)
	if len(got) != 2 || got[0].pid != 11 || got[1].pid != 20 {
		t.Errorf("collapse = %+v", got)
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"serve --token abc123 --port 80":      "serve --token ••• --port 80",
		"serve --api-key=abc --verbose":       "serve --api-key=••• --verbose",
		"serve --token --port 80":             "serve --token --port 80",
		"env DB_PASSWORD=hunter2 run":         "env DB_PASSWORD=••• run",
		"psql postgres://ada:pw@localhost/db": "psql postgres://ada:•••@localhost/db",
		"uvicorn main:app --port 8000":        "uvicorn main:app --port 8000",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProgram(t *testing.T) {
	for in, want := range map[string]string{
		"node /a/node_modules/.bin/vite --host":     "vite",
		"node /a/node_modules/vite/bin/vite.js":     "vite",
		"node /opt/homebrew/bin/npm run dev":        "npm",
		"node server.js":                            "server.js",
		"/usr/bin/python3 -m http.server 8000":      "http.server",
		"/x/.venv/bin/python3 /x/.venv/bin/uvicorn": "uvicorn",
		"-zsh":              "zsh",
		"/usr/bin/postgres": "postgres",
	} {
		if got := Program(in); got != want {
			t.Errorf("Program(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestScanSystem runs against the real lsof and ps, so CI covers the output
// format of every supported platform.
func TestScanSystem(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof is not installed")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	got, err := New().Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got, func(l Listener) bool { return l.Port == port })
	if i < 0 {
		t.Fatalf("port %d not found in %+v", port, got)
	}
	l := got[i]
	cwd, _ := os.Getwd()
	if l.PID != os.Getpid() || l.Cwd != cwd || l.Command == "" || l.StartedAt.IsZero() {
		t.Errorf("incomplete listener: %+v (want pid %d, cwd %s)", l, os.Getpid(), cwd)
	}
}
