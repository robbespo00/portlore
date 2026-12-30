package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, warning, err := Open(path)
	if err != nil || warning != "" {
		t.Fatalf("Open: %v, warning %q", err, warning)
	}
	return s
}

func api(port int) Record {
	return Record{Identity: "/dev/api#uvicorn", Kind: "project", Name: "api", Port: port, Remember: true}
}

func TestAnnotationsFollowTheProject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "memory.json")
	s := open(t, path)
	first := s.Observe([]Record{api(8000)}, t0)[0]
	if err := s.Annotate(first.ID, "Billing", "ask Ada"); err != nil {
		t.Fatal(err)
	}

	s = open(t, path) // survives a restart
	moved := s.Observe([]Record{api(8001)}, t0.Add(time.Hour))[0]
	if moved.ID != first.ID || moved.CustomName != "Billing" || moved.Note != "ask Ada" || moved.Port != 8001 {
		t.Errorf("record did not follow the project: %+v", moved)
	}
	if !moved.FirstSeen.Equal(t0) {
		t.Errorf("FirstSeen = %v", moved.FirstSeen)
	}
}

func TestTwoCopiesKeepTheirRecords(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "m.json"))
	a := s.Observe([]Record{api(8000)}, t0)[0]
	// A second copy starts and is reported first; the original keeps its record.
	got := s.Observe([]Record{api(7999), api(8000)}, t0.Add(time.Second))
	if got[1].ID != a.ID || got[0].ID == a.ID {
		t.Errorf("records were swapped: %+v", got)
	}
	if n := len(s.Records()); n != 2 {
		t.Errorf("%d records, want 2", n)
	}
}

func TestForgettingAndExpiry(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "m.json"))
	noted := api(8000)
	noted.Identity = "noted"
	app := Record{Identity: "exe:Spotify", Name: "Spotify", Port: 57621}
	got := s.Observe([]Record{noted, api(8001), app}, t0)
	if err := s.Annotate(got[0].ID, "", "keep me"); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Records()); n != 2 {
		t.Errorf("apps should not be remembered: %d records", n)
	}
	s.Observe(nil, t0.Add(retention+time.Hour))
	left := s.Records()
	if len(left) != 1 || left[0].Note != "keep me" {
		t.Errorf("after expiry: %+v", left)
	}
	if err := s.Forget(left[0].ID); err != nil || len(s.Records()) != 0 {
		t.Errorf("Forget: %v, %+v", err, s.Records())
	}
	if err := s.Forget("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Forget(unknown) = %v", err)
	}
}

func TestFlushIsThrottled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.json")
	s := open(t, path)
	modified := func() string { b, _ := os.ReadFile(path); return string(b) }

	s.Observe([]Record{api(8000)}, t0)
	_ = s.Flush(t0, false)
	before := modified()
	s.Observe([]Record{api(8000)}, t0.Add(10*time.Second))
	_ = s.Flush(t0.Add(10*time.Second), false)
	if modified() != before {
		t.Error("written although only LastSeen moved")
	}
	s.Observe([]Record{api(8000)}, t0.Add(2*time.Minute))
	_ = s.Flush(t0.Add(2*time.Minute), false)
	if modified() == before {
		t.Error("LastSeen never reached the disk")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
}

func TestBrokenFileIsSetAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.json")
	_ = os.WriteFile(path, []byte("{oops"), 0o600)
	_, warning, err := Open(path)
	if err != nil || !strings.Contains(warning, ".broken-") {
		t.Fatalf("warning %q, err %v", warning, err)
	}
	if found, _ := filepath.Glob(path + ".broken-*"); len(found) != 1 {
		t.Errorf("backup = %v", found)
	}
	_ = os.WriteFile(path, []byte(`{"version":99}`), 0o600)
	if _, _, err := Open(path); err == nil {
		t.Error("a newer format should be refused")
	}
}
