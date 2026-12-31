package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/robbespo00/portlore/internal/engine"
)

func newApp(t *testing.T) (*app, *bytes.Buffer) {
	out := &bytes.Buffer{}
	return &app{out: out, err: out, version: "test", home: t.TempDir(),
		memory:  filepath.Join(t.TempDir(), "memory.json"),
		openURL: func(url string) error { out.WriteString(url); return nil }}, out
}

// unused returns a dashboard port nobody answers on, so commands scan for
// themselves instead of asking a portlore that happens to be running.
func unused(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{"nope"}, {"free", "x"}, {"which"}, {"ls", "extra"}, {"free", "--bad"}} {
		a, out := newApp(t)
		if err := a.run(context.Background(), args); !errors.Is(err, errUsage) || !strings.Contains(out.String(), "Usage") {
			t.Errorf("%v: err %v, output %q", args, err, out)
		}
	}
}

func TestFreeWithoutDashboard(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	busy := ln.Addr().(*net.TCPAddr).Port

	a, out := newApp(t)
	if err := a.run(context.Background(), []string{"free", "--port", unused(t), strconv.Itoa(busy)}); err != nil {
		t.Fatal(err)
	}
	if got, err := strconv.Atoi(strings.TrimSpace(out.String())); err != nil || got <= busy {
		t.Errorf("free printed %q, want a port above %d", out, busy)
	}
}

func TestMatch(t *testing.T) {
	services := []engine.Service{
		{Name: "shop", Port: 3000, URL: "a"},
		{Name: "shop-admin", Port: 3001, URL: "b"},
		{Name: "Radar", Port: 8000, URL: "c"},
		{Name: "Postgres", Port: 5432},
	}
	for query, want := range map[string]string{"3001": "b", "shop": "a", "rad": "c", "admin": "b"} {
		if got, err := match(services, query); err != nil || got.URL != want {
			t.Errorf("match(%s) = %q, %v", query, got.URL, err)
		}
	}
	for _, query := range []string{"sho", "postgres", "nope"} {
		if got, err := match(services, query); err == nil {
			t.Errorf("match(%s) = %+v, want an error", query, got)
		}
	}
}

func TestListenKeepsLoopback(t *testing.T) {
	port, _ := strconv.Atoi(unused(t))
	addresses := map[string]int{"127.0.0.1": 1, "0.0.0.0": 1}
	if ln, err := net.Listen("tcp", "[::1]:0"); err == nil { // some CI machines lack IPv6
		ln.Close()
		addresses["::1"] = 2
	}
	for address, want := range addresses {
		listeners, err := listen(address, port)
		if err != nil {
			t.Fatalf("%s: %v", address, err)
		}
		if len(listeners) != want {
			t.Errorf("%s: %d listeners, want %d", address, len(listeners), want)
		}
		conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Errorf("%s: loopback does not answer: %v", address, err)
		} else {
			conn.Close()
		}
		for _, ln := range listeners {
			ln.Close()
		}
	}
}

func TestWatchFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portlore")
	write := func(data string) {
		// Upgrades replace the file; they do not write into it.
		if err := os.WriteFile(path+".new", []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	changed := make(chan struct{})
	go watchFile(t.Context(), path, 10*time.Millisecond, func() { close(changed) })

	select {
	case <-changed:
		t.Fatal("reported a change that did not happen")
	case <-time.After(100 * time.Millisecond):
	}
	_ = os.Remove(path)
	time.Sleep(30 * time.Millisecond)
	write("two!")
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("missed the upgrade")
	}
}

func TestHelp(t *testing.T) {
	a, out := newApp(t)
	if err := a.run(t.Context(), []string{"help"}); err != nil || out.String() != usage {
		t.Errorf("help: %v\n%s", err, out)
	}
	for name, text := range about {
		if !strings.Contains(usage, "portlore "+name) {
			t.Errorf("%s is missing from the general help", name)
		}
		a, out := newApp(t)
		err := a.run(t.Context(), []string{"help", name})
		if !errors.Is(err, flag.ErrHelp) || !strings.Contains(out.String(), text) || !strings.HasPrefix(out.String(), "Usage: portlore "+name) {
			t.Errorf("help %s: %v\n%s", name, err, out)
		}
	}
	if err := a.run(t.Context(), []string{"help", "nope"}); !errors.Is(err, errUsage) {
		t.Errorf("help nope: %v", err)
	}
}
