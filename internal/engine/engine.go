// Package engine turns raw listeners into the services portlore shows. It
// combines the port scan, containers, project metadata, page titles and
// memory into one snapshot.
package engine

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/robbespo00/portlore/internal/docker"
	"github.com/robbespo00/portlore/internal/ports"
	"github.com/robbespo00/portlore/internal/probe"
	"github.com/robbespo00/portlore/internal/scan"
	"github.com/robbespo00/portlore/internal/store"
)

// Service is one entry in the dashboard, live or remembered.
type Service struct {
	ID          string    `json:"id"`
	Live        bool      `json:"live"`
	Kind        string    `json:"kind"`
	Port        int       `json:"port"`
	OtherPorts  []int     `json:"otherPorts,omitempty"`
	Name        string    `json:"name"`     // the user's name, or AutoName
	AutoName    string    `json:"autoName"` // what portlore would call it
	Title       string    `json:"title,omitempty"`
	Description string    `json:"description,omitempty"`
	Note        string    `json:"note,omitempty"`
	Stack       string    `json:"stack,omitempty"`
	Dir         string    `json:"dir,omitempty"` // ~ stands for the home directory
	Command     string    `json:"command,omitempty"`
	URL         string    `json:"url,omitempty"` // set when the port serves HTTP
	Icon        bool      `json:"icon,omitempty"`
	Exposed     bool      `json:"exposed,omitempty"` // reachable from other machines
	PID         int       `json:"pid,omitempty"`
	StartedAt   time.Time `json:"startedAt,omitzero"`
	LastSeen    time.Time `json:"lastSeen"`
	// Remembered services stay listed after they stop.
	Remembered bool `json:"remembered"`
	// TakenBy names the live service on a remembered service's port.
	TakenBy string `json:"takenBy,omitempty"`
}

// Snapshot is the state of the machine at one moment.
type Snapshot struct {
	Services []Service `json:"services"`
	TakenAt  time.Time `json:"takenAt"`
}

// PortStatus answers "what about port N?".
type PortStatus struct {
	Port    int      `json:"port"`
	Status  string   `json:"status"` // live, remembered, portlore, busy or free
	Service *Service `json:"service,omitempty"`
}

// Scanner, Containers and Prober are the engine's views of the outside world.
type (
	Scanner interface {
		Scan(context.Context) ([]scan.Listener, error)
	}
	Containers interface {
		List(context.Context) []docker.Container
	}
	Prober interface {
		Probe(ctx context.Context, dialHost string, port int) probe.Page
	}
)

// Engine produces snapshots. It is safe for concurrent use.
type Engine struct {
	Scanner    Scanner
	Containers Containers
	Prober     Prober
	Store      *store.Store
	Home       string

	refreshing sync.Mutex // held while scanning, so callers share one scan

	mu       sync.RWMutex
	snapshot Snapshot
	busy     map[int]bool // every port in use, hidden ones included
	own      map[int]bool // the dashboard's own port
	icons    map[string]Icon
	pages    map[pageKey]cachedPage // only touched while refreshing
}

// Icon is a favicon as served by the service itself.
type Icon struct {
	Data []byte
	Type string
}

type pageKey struct {
	owner string
	port  int
}

type cachedPage struct {
	probe.Page
	next     time.Time // when to ask again
	failures int
}

const (
	pageTTL       = 10 * time.Minute
	maxBackoff    = 5 * time.Minute
	firstRetry    = 3 * time.Second
	probesAtATime = 16
)

// firstEphemeral is where the ports that systems hand out at random begin.
const firstEphemeral = 49152

// notHTTP lists ports whose protocols are known; probing them would only
// leave errors in their logs.
var notHTTP = []int{22, 25, 53, 1433, 1521, 3306, 5432, 5672, 6379, 9092, 11211, 27017}

// found is a live service before it meets its memory.
type found struct {
	record    store.Record
	owner     string // pid or container, for the page cache
	ports     []int
	addrs     []string
	exposed   bool
	pid       int
	ancestors []int
	startedAt time.Time
}

// Snapshot returns the current state, scanning again if the last result is
// older than maxAge.
func (e *Engine) Snapshot(ctx context.Context, maxAge time.Duration) (Snapshot, error) {
	if s, ok := e.fresh(maxAge); ok {
		return s, nil
	}
	e.refreshing.Lock()
	defer e.refreshing.Unlock()
	if s, ok := e.fresh(maxAge); ok { // someone else just did it
		return s, nil
	}
	return e.refresh(ctx)
}

func (e *Engine) fresh(maxAge time.Duration) (Snapshot, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.snapshot, !e.snapshot.TakenAt.IsZero() && time.Since(e.snapshot.TakenAt) < maxAge
}

func (e *Engine) refresh(ctx context.Context) (Snapshot, error) {
	listeners, err := e.Scanner.Scan(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	live := e.gather(listeners, e.Containers.List(ctx))
	pages := e.readPages(ctx, live)
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err // pages may be missing; keep the old snapshot
	}

	busy, own := map[int]bool{}, map[int]bool{}
	for _, l := range listeners {
		busy[l.Port] = true
		if l.PID == os.Getpid() {
			own[l.Port] = true
		}
	}
	sightings := make([]store.Record, len(live))
	main := make([]probe.Page, len(live))
	for i, f := range live {
		port, page := mainPort(f, pages)
		f.record.Port, f.record.Web = port, page.Web
		f.record.Title = page.Title
		f.record.Description = cmp.Or(page.Description, f.record.Description)
		sightings[i], main[i] = f.record, page
		for _, p := range f.ports {
			busy[p] = true
		}
	}

	now := time.Now()
	records := e.Store.Observe(sightings, now)
	if err := e.Store.Flush(now, false); err != nil {
		return Snapshot{}, err
	}

	icons := map[string]Icon{}
	services := make([]Service, 0, len(records))
	liveIDs := map[string]bool{}
	for i, r := range records {
		f, page := live[i], main[i]
		s := e.service(r)
		s.Live, s.PID, s.StartedAt, s.Exposed = true, f.pid, f.startedAt, f.exposed
		s.OtherPorts = slices.DeleteFunc(slices.Clone(f.ports), func(p int) bool { return p == r.Port })
		if page.Web {
			s.URL = fmt.Sprintf("%s://%s:%d", page.Scheme, urlHost(f.addrs), r.Port)
		}
		if len(page.Icon) > 0 {
			icons[r.ID] = Icon{page.Icon, page.IconType}
			s.Icon = true
		}
		services = append(services, s)
		liveIDs[r.ID] = true
	}
	services = append(services, e.asleep(liveIDs, services)...)
	slices.SortStableFunc(services, func(a, b Service) int { return cmp.Compare(a.Port, b.Port) })

	snapshot := Snapshot{Services: services, TakenAt: now}
	e.mu.Lock()
	e.snapshot, e.busy, e.own, e.icons = snapshot, busy, own, icons
	e.mu.Unlock()
	return snapshot, nil
}

// gather groups listeners by process and swaps container proxies for the
// containers behind them.
func (e *Engine) gather(listeners []scan.Listener, containers []docker.Container) []found {
	var live []found
	published := map[int]bool{}
	for _, c := range containers {
		addrs := []string{"127.0.0.1"}
		live = append(live, found{
			record: identifyContainer(c), owner: "container:" + c.Name,
			ports: c.Ports, addrs: addrs, exposed: c.Exposed,
		})
		for _, p := range c.Ports {
			published[p] = true
		}
	}

	byPID := map[int]int{}
	for _, l := range listeners {
		if l.PID == os.Getpid() || published[l.Port] && docker.IsProxy(l.Exe+" "+l.Command) {
			continue
		}
		i, seen := byPID[l.PID]
		if !seen {
			i = len(live)
			byPID[l.PID] = i
			live = append(live, found{
				record: identify(l, e.Home), owner: fmt.Sprintf("pid:%d", l.PID),
				pid: l.PID, ancestors: l.Ancestors, startedAt: l.StartedAt,
			})
		}
		f := &live[i]
		f.ports = append(f.ports, l.Port)
		f.addrs = append(f.addrs, l.Addrs...)
		f.exposed = f.exposed || slices.ContainsFunc(l.Addrs, func(a string) bool { return !isLoopback(a) })
	}
	return mergeHelpers(live)
}

// mergeHelpers folds the processes a tool starts for itself into the tool.
// Ollama, for one, runs each loaded model in a child with a port of its own.
func mergeHelpers(live []found) []found {
	parentOf := func(i int) int { // the outermost one, so that chains collapse
		for _, pid := range slices.Backward(live[i].ancestors) {
			for j, f := range live {
				if f.pid == pid && f.record.Identity == live[i].record.Identity {
					return j
				}
			}
		}
		return -1
	}
	merged := make([]bool, len(live))
	for i := range live {
		if !isTool(live[i].record) {
			continue
		}
		if j := parentOf(i); j >= 0 {
			live[j].ports = append(live[j].ports, live[i].ports...)
			live[j].addrs = append(live[j].addrs, live[i].addrs...)
			live[j].exposed = live[j].exposed || live[i].exposed
			merged[i] = true
		}
	}
	kept := live[:0:0]
	for i, f := range live {
		if !merged[i] {
			kept = append(kept, f)
		}
	}
	return kept
}

// readPages returns the page behind every port worth asking, from the cache
// when possible.
func (e *Engine) readPages(ctx context.Context, live []found) map[pageKey]probe.Page {
	now := time.Now()
	type job struct {
		key  pageKey
		host string
	}
	var jobs []job
	cache := map[pageKey]cachedPage{} // forgets processes that are gone
	for _, f := range live {
		if f.record.Kind == KindSystem {
			continue
		}
		for _, port := range f.ports {
			if slices.Contains(notHTTP, port) {
				continue
			}
			key := pageKey{f.owner, port}
			if old, ok := e.pages[key]; ok {
				cache[key] = old
				if now.Before(old.next) {
					continue
				}
			}
			jobs = append(jobs, job{key, dialHost(f.addrs)})
		}
	}

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		slots = make(chan struct{}, probesAtATime)
	)
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			page := e.Prober.Probe(ctx, j.host, j.key.port)
			mu.Lock()
			defer mu.Unlock()
			cache[j.key] = remember(cache[j.key], page, now)
		}()
	}
	wg.Wait()
	e.pages = cache

	pages := make(map[pageKey]probe.Page, len(cache))
	for key, c := range cache {
		pages[key] = c.Page
	}
	return pages
}

// remember merges a new answer into the cache. Servers are often probed while
// they are still starting, so silence is retried soon at first, then rarely.
func remember(old cachedPage, page probe.Page, now time.Time) cachedPage {
	if page.Web {
		return cachedPage{Page: page, next: now.Add(pageTTL)}
	}
	wait := min(firstRetry<<min(old.failures, 10), maxBackoff)
	return cachedPage{Page: old.Page, failures: old.failures + 1, next: now.Add(wait)}
}

// mainPort picks the port a person would open: the first that serves a page
// with a title, then the first that speaks HTTP, then the lowest.
func mainPort(f found, pages map[pageKey]probe.Page) (int, probe.Page) {
	slices.Sort(f.ports)
	candidates := f.ports
	if isTool(f.record) && candidates[0] < firstEphemeral {
		// A tool is known by its fixed port, not by one it got at random.
		candidates = slices.DeleteFunc(slices.Clone(candidates), func(p int) bool { return p >= firstEphemeral })
	}
	best := candidates[0]
	var bestPage probe.Page
	for _, port := range candidates {
		page := pages[pageKey{f.owner, port}]
		if page.Title != "" {
			return port, page
		}
		if page.Web && !bestPage.Web {
			best, bestPage = port, page
		}
	}
	return best, bestPage
}

func (e *Engine) asleep(liveIDs map[string]bool, live []Service) []Service {
	holder := map[int]string{}
	for _, s := range live {
		for _, p := range append([]int{s.Port}, s.OtherPorts...) {
			holder[p] = s.Name
		}
	}
	var asleep []Service
	for _, r := range e.Store.Records() {
		if !liveIDs[r.ID] {
			if isTool(r) && r.Port >= firstEphemeral && r.CustomName == "" && r.Note == "" {
				_ = e.Store.Forget(r.ID) // a random port will not come back
				continue
			}
			s := e.service(r)
			s.TakenBy = holder[r.Port]
			asleep = append(asleep, s)
		}
	}
	return asleep
}

func (e *Engine) service(r store.Record) Service {
	return Service{
		ID: r.ID, Kind: r.Kind, Port: r.Port,
		Name: cmp.Or(r.CustomName, r.Name), AutoName: r.Name,
		Title: r.Title, Description: r.Description, Note: r.Note, Stack: r.Stack,
		Dir: e.tilde(r.Dir), Command: r.Command, LastSeen: r.LastSeen,
		Remembered: r.Kept(),
	}
}

func (e *Engine) tilde(dir string) string {
	if rest, ok := strings.CutPrefix(dir, e.Home); ok && e.Home != "" && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return dir
}

// NextFree returns the first port from start that nothing uses and no
// remembered service calls home.
func (e *Engine) NextFree(ctx context.Context, start int) (int, error) {
	snapshot, err := e.Snapshot(ctx, 2*time.Second)
	if err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for _, s := range snapshot.Services {
		taken[s.Port] = true
	}
	e.mu.RLock()
	busy := e.busy
	e.mu.RUnlock()
	return ports.Next(start, func(p int) bool { return taken[p] || busy[p] })
}

// Port reports what is known about one port.
func (e *Engine) Port(ctx context.Context, port int) (PortStatus, error) {
	if port < 1 || port > 65535 {
		return PortStatus{}, fmt.Errorf("port %d is out of range", port)
	}
	snapshot, err := e.Snapshot(ctx, 2*time.Second)
	if err != nil {
		return PortStatus{}, err
	}
	e.mu.RLock()
	own := e.own[port]
	e.mu.RUnlock()
	if own {
		return PortStatus{Port: port, Status: "portlore"}, nil
	}
	status := PortStatus{Port: port, Status: "free"}
	for _, s := range snapshot.Services {
		if s.Live && (s.Port == port || slices.Contains(s.OtherPorts, port)) {
			return PortStatus{port, "live", &s}, nil
		}
		if s.Port == port && status.Service == nil {
			status = PortStatus{port, "remembered", &s}
		}
	}
	if !ports.Bindable(port) {
		// Something portlore cannot see, such as another user's process.
		status.Status = "busy"
	}
	return status, nil
}

// Icon returns the favicon of a live service.
func (e *Engine) Icon(id string) (Icon, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	icon, ok := e.icons[id]
	return icon, ok
}

// Annotate names a service and attaches a note to it.
func (e *Engine) Annotate(id, name, note string) error {
	defer e.invalidate()
	return e.Store.Annotate(id, name, note)
}

// Forget drops a service from memory. A live one would come straight back,
// so callers should only offer this for services that are asleep.
func (e *Engine) Forget(id string) error {
	defer e.invalidate()
	return e.Store.Forget(id)
}

func (e *Engine) invalidate() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.snapshot.TakenAt = time.Time{}
}

// Watch refreshes in the background until ctx ends, so that services are
// remembered even when nobody has the dashboard open.
func (e *Engine) Watch(ctx context.Context, every time.Duration, onError func(error)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if _, err := e.Snapshot(ctx, every/2); err != nil && ctx.Err() == nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func isLoopback(addr string) bool {
	return strings.HasPrefix(addr, "127.") || addr == "[::1]"
}

// dialHost picks an address that reaches a listener bound to addrs.
func dialHost(addrs []string) string {
	for _, a := range addrs {
		if a == "*" || a == "0.0.0.0" || strings.HasPrefix(a, "127.") {
			return "127.0.0.1"
		}
	}
	for _, a := range addrs {
		if a == "[::1]" || a == "[::]" {
			return "::1"
		}
	}
	if len(addrs) == 0 {
		return "127.0.0.1"
	}
	return strings.Trim(addrs[0], "[]")
}

// urlHost is dialHost as it should appear in a link.
func urlHost(addrs []string) string {
	switch host := dialHost(addrs); {
	case host == "127.0.0.1" || host == "::1":
		return "localhost"
	case strings.Contains(host, ":"):
		return "[" + host + "]"
	default:
		return host
	}
}
