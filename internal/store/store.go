// Package store is portlore's memory: which services have been seen, where
// they lived, and what the user calls them.
package store

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	formatVersion = 1
	// Idle records without a name or note are dropped after this long.
	retention = 90 * 24 * time.Hour
	// How stale LastSeen may get on disk when nothing else changed.
	saveEvery = time.Minute
)

// ErrNotFound is returned for unknown record IDs.
var ErrNotFound = errors.New("service not found")

// Record is one remembered service. It is tied to an Identity (a project
// folder plus program, or a container), not to a port, so names and notes
// follow the project when its port changes.
type Record struct {
	ID          string    `json:"id"`
	Identity    string    `json:"identity"`
	Kind        string    `json:"kind"`
	Name        string    `json:"name"`
	Title       string    `json:"title,omitempty"` // last page title seen
	Description string    `json:"description,omitempty"`
	Stack       string    `json:"stack,omitempty"`
	Port        int       `json:"port"`
	Web         bool      `json:"web,omitempty"`
	Dir         string    `json:"dir,omitempty"`
	Command     string    `json:"command,omitempty"`
	FirstSeen   time.Time `json:"firstSeen"`
	LastSeen    time.Time `json:"lastSeen"`

	// Set by the user.
	CustomName string `json:"customName,omitempty"`
	Note       string `json:"note,omitempty"`

	// Remember is false for things that should not be listed once they stop,
	// such as desktop apps, unless the user annotated them.
	Remember bool `json:"remember"`
}

// Kept reports whether the record outlives its process.
func (r Record) Kept() bool { return r.Remember || r.CustomName != "" || r.Note != "" }

type file struct {
	Version  int      `json:"version"`
	Services []Record `json:"services"`
}

// Store holds the records in memory and mirrors them to a JSON file.
type Store struct {
	path string

	mu      sync.Mutex
	records map[string]Record
	dirty   bool
	savedAt time.Time
}

// Open loads the store at path, which does not have to exist yet. A file that
// cannot be parsed is set aside, never overwritten; the returned warning says
// where it went.
func Open(path string) (s *Store, warning string, err error) {
	s = &Store{path: path, records: map[string]Record{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("reading memory: %w", err)
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		aside := fmt.Sprintf("%s.broken-%d", path, time.Now().Unix())
		if err := os.Rename(path, aside); err != nil {
			return nil, "", fmt.Errorf("setting aside unreadable memory: %w", err)
		}
		return s, "memory file was unreadable and has been moved to " + aside, nil
	}
	if f.Version > formatVersion {
		return nil, "", fmt.Errorf("%s was written by a newer version of portlore", path)
	}
	for _, r := range f.Services {
		s.records[r.ID] = r
	}
	return s, "", nil
}

// Observe reconciles the records with what is running now and returns the
// record for each sighting, in the same order.
//
// Several live services can share an identity (two copies of one project).
// Each sighting first claims the record that already had its port; the rest
// take over whatever is left for that identity, or start a new record.
func (s *Store) Observe(sightings []Record, now time.Time) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()

	byIdentity := map[string][]Record{}
	for _, r := range s.records {
		byIdentity[r.Identity] = append(byIdentity[r.Identity], r)
	}
	for _, rs := range byIdentity {
		slices.SortFunc(rs, func(a, b Record) int { // most recently seen first
			return cmp.Or(b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.ID, b.ID))
		})
	}

	claimed := map[string]bool{}
	matches := make([]string, len(sightings))
	claim := func(i int, ok func(Record) bool) {
		if matches[i] != "" {
			return
		}
		for _, r := range byIdentity[sightings[i].Identity] {
			if !claimed[r.ID] && ok(r) {
				claimed[r.ID] = true
				matches[i] = r.ID
				return
			}
		}
	}
	for i, seen := range sightings {
		claim(i, func(r Record) bool { return r.Port == seen.Port })
	}
	for i := range sightings {
		claim(i, func(Record) bool { return true })
	}

	result := make([]Record, len(sightings))
	for i, seen := range sightings {
		old, known := s.records[matches[i]]
		seen.LastSeen = now
		if known {
			seen.ID, seen.FirstSeen = old.ID, old.FirstSeen
			seen.CustomName, seen.Note = old.CustomName, old.Note
			// A server that is still starting has no page to read yet.
			seen.Title = cmp.Or(seen.Title, old.Title)
			seen.Description = cmp.Or(seen.Description, old.Description)
		} else {
			seen.ID, seen.FirstSeen = newID(), now
		}
		claimed[seen.ID] = true

		unchanged := old
		unchanged.LastSeen = now
		if seen.Kept() && seen != unchanged {
			s.dirty = true
		}
		s.records[seen.ID] = seen
		result[i] = seen
	}

	for id, r := range s.records {
		if claimed[id] {
			continue
		}
		expired := r.CustomName == "" && r.Note == "" && now.Sub(r.LastSeen) > retention
		if !r.Kept() || expired {
			s.dirty = s.dirty || r.Kept()
			delete(s.records, id)
		}
	}
	return result
}

// Records returns everything worth remembering, ordered by port.
func (s *Store) Records() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kept()
}

func (s *Store) kept() []Record {
	kept := make([]Record, 0, len(s.records))
	for _, r := range s.records {
		if r.Kept() {
			kept = append(kept, r)
		}
	}
	slices.SortFunc(kept, func(a, b Record) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.ID, b.ID))
	})
	return kept
}

// Annotate sets the user's name and note for a service. Empty strings clear
// them.
func (s *Store) Annotate(id, name, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	if !ok {
		return ErrNotFound
	}
	r.CustomName, r.Note = name, note
	s.records[id] = r
	return s.save(time.Now())
}

// Forget deletes a service from memory.
func (s *Store) Forget(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[id]; !ok {
		return ErrNotFound
	}
	delete(s.records, id)
	return s.save(time.Now())
}

// Flush writes pending changes. Unless force is set, a store where only the
// last-seen times moved is written at most once a minute.
func (s *Store) Flush(now time.Time, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !force && !s.dirty && now.Sub(s.savedAt) < saveEvery {
		return nil
	}
	return s.save(now)
}

// save replaces the file atomically, so a crash cannot leave half of it.
func (s *Store) save(now time.Time) error {
	data, err := json.MarshalIndent(file{Version: formatVersion, Services: s.kept()}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("saving memory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".memory-*") // created with mode 0600
	if err != nil {
		return fmt.Errorf("saving memory: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(data, '\n'))
	if err := errors.Join(err, tmp.Close()); err != nil {
		return fmt.Errorf("saving memory: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("saving memory: %w", err)
	}
	s.dirty, s.savedAt = false, now
	return nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b) // never fails since Go 1.24
	return hex.EncodeToString(b)
}
