package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/robbespo00/portlore/internal/docker"
	"github.com/robbespo00/portlore/internal/probe"
	"github.com/robbespo00/portlore/internal/scan"
	"github.com/robbespo00/portlore/internal/store"
)

type world struct {
	listeners  []scan.Listener
	containers []docker.Container
	pages      map[int]probe.Page
}

func (w *world) Scan(context.Context) ([]scan.Listener, error) { return w.listeners, nil }
func (w *world) List(context.Context) []docker.Container       { return w.containers }
func (w *world) Probe(_ context.Context, _ string, port int) probe.Page {
	return w.pages[port]
}

func newEngine(t *testing.T, w *world) *Engine {
	t.Helper()
	// Outside /tmp, because temporary projects are deliberately not remembered.
	home := "/home/test"
	s, _, err := store.Open(filepath.Join(t.TempDir(), "memory.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{Scanner: w, Containers: w, Prober: w, Store: s, Home: home}
}

func look(t *testing.T, e *Engine) map[int]Service {
	t.Helper()
	e.invalidate()
	snapshot, err := e.Snapshot(context.Background(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	byPort := map[int]Service{}
	for _, s := range snapshot.Services {
		byPort[s.Port] = s
	}
	return byPort
}

func postgres(port int) scan.Listener {
	return scan.Listener{Port: port, Addrs: []string{"127.0.0.1"}, PID: 70, Exe: "/opt/homebrew/bin/postgres",
		Command: "/opt/homebrew/bin/postgres -D /opt/homebrew/var/pg", Cwd: "/opt/homebrew/var/pg"}
}

func TestServiceSleepsAndItsPortStaysReserved(t *testing.T) {
	const port = 45871
	w := &world{listeners: []scan.Listener{postgres(port)}}
	e := newEngine(t, w)
	live := look(t, e)[port]
	if !live.Live || live.Name != "PostgreSQL" || live.Exposed {
		t.Fatalf("live = %+v", live)
	}
	if err := e.Annotate(live.ID, "Main DB", "used by billing"); err != nil {
		t.Fatal(err)
	}

	w.listeners = nil
	asleep := look(t, e)[port]
	if asleep.Live || asleep.Name != "Main DB" || asleep.AutoName != "PostgreSQL" || asleep.Note != "used by billing" {
		t.Errorf("asleep = %+v", asleep)
	}
	if got, err := e.NextFree(context.Background(), port); err != nil || got == port {
		t.Errorf("NextFree handed out a remembered port: %d, %v", got, err)
	}
	if st, _ := e.Port(context.Background(), port); st.Status != "remembered" {
		t.Errorf("status = %+v", st)
	}

	w.listeners = []scan.Listener{{Port: port, Addrs: []string{"*"}, PID: 71, Command: "squatter"}}
	e.invalidate()
	snapshot, _ := e.Snapshot(context.Background(), time.Hour)
	for _, s := range snapshot.Services {
		if !s.Live && s.TakenBy != "squatter" {
			t.Errorf("TakenBy = %q", s.TakenBy)
		}
		if s.Live && !s.Exposed {
			t.Error("a wildcard listener is reachable from outside")
		}
	}

	if err := e.Forget(live.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.Port(context.Background(), port); st.Status != "live" {
		t.Errorf("status = %+v", st)
	}
}

func TestMainPortIsTheOneWithAPage(t *testing.T) {
	l := func(port int) scan.Listener {
		return scan.Listener{Port: port, Addrs: []string{"[::1]"}, PID: 9, Command: "node /x/node_modules/.bin/vite"}
	}
	w := &world{
		listeners: []scan.Listener{l(4000), l(5173)},
		pages:     map[int]probe.Page{4000: {Web: true, Scheme: "http"}, 5173: {Web: true, Scheme: "http", Title: "Shop", Icon: []byte("x"), IconType: "image/png"}},
	}
	e := newEngine(t, w)
	s := look(t, e)[5173]
	if s.URL != "http://localhost:5173" || len(s.OtherPorts) != 1 || s.OtherPorts[0] != 4000 || s.Stack != "Vite" || !s.Icon {
		t.Errorf("service = %+v", s)
	}
	if icon, ok := e.Icon(s.ID); !ok || string(icon.Data) != "x" {
		t.Errorf("icon = %+v, %v", icon, ok)
	}
}

func TestContainersReplaceTheirProxy(t *testing.T) {
	w := &world{
		listeners: []scan.Listener{
			{Port: 8080, PID: 5, Addrs: []string{"*"}, Exe: "/Applications/Docker.app/Contents/MacOS/com.docker.backend"},
			{Port: 9999, PID: 5, Addrs: []string{"127.0.0.1"}, Exe: "/Applications/Docker.app/Contents/MacOS/com.docker.backend"},
		},
		containers: []docker.Container{{Name: "shop-web-1", Image: "nginx", Ports: []int{8080}, Exposed: true,
			ComposeProject: "shop", ComposeService: "web", ComposeDir: "/home/test/shop"}},
	}
	got := look(t, newEngine(t, w))
	web := got[8080]
	if web.Kind != KindContainer || web.Name != "shop/web" || web.Command != "docker compose up -d web" || web.Dir != "~/shop" {
		t.Errorf("container = %+v", web)
	}
	if got[9999].Name != "Docker" {
		t.Errorf("Docker's own port = %+v", got[9999])
	}
}

func TestIdentify(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "radar")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[project]\nname=\"radar\"\n"), 0o644)
	tests := []struct {
		name       string
		in         scan.Listener
		kind, want string
	}{
		{"project", scan.Listener{Command: "/v/bin/python /v/bin/uvicorn x:app", Cwd: dir}, KindProject, "radar"},
		{"airplay", scan.Listener{Exe: "/System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter", Cwd: "/"}, KindSystem, "AirPlay Receiver"},
		{"desktop app", scan.Listener{Exe: "/Applications/Spotify.app/Contents/MacOS/Spotify", Command: "/Applications/Spotify.app/Contents/MacOS/Spotify", Cwd: "/"}, KindService, "Spotify"},
		{"framework python", scan.Listener{Exe: "/opt/py/Resources/Python.app/Contents/MacOS/Python", Command: "/opt/py/Resources/Python.app/Contents/MacOS/Python -m http.server", Cwd: home}, KindService, "http.server"},
		{"database title", scan.Listener{Exe: "postgres", Command: "postgres: checkpointer", Cwd: "/opt/homebrew/var"}, KindService, "PostgreSQL"},
	}
	for _, tt := range tests {
		if got := identify(tt.in, home); got.Kind != tt.kind || got.Name != tt.want {
			t.Errorf("%s: got %s %q, want %s %q", tt.name, got.Kind, got.Name, tt.kind, tt.want)
		}
	}
}

func TestToolHelpersAreNotServices(t *testing.T) {
	loopback := []string{"127.0.0.1"}
	app := scan.Listener{Port: 64875, PID: 20, Addrs: loopback, Exe: "/Applications/Ollama.app/Contents/MacOS/Ollama", Command: "/Applications/Ollama.app/Contents/MacOS/Ollama"}
	serve := scan.Listener{Port: 11434, PID: 21, Ancestors: []int{20}, Addrs: loopback, Command: "/Applications/Ollama.app/Contents/Resources/ollama serve"}
	runner := scan.Listener{Port: 51000, PID: 22, Ancestors: []int{21, 20}, Addrs: loopback, Command: "/Applications/Ollama.app/Contents/Resources/ollama runner --port 51000"}
	for name, listeners := range map[string][]scan.Listener{
		"app, server and model": {serve, runner, app},
		"server and model":      {serve, runner},
	} {
		w := &world{listeners: listeners, pages: map[int]probe.Page{
			11434: {Web: true, Scheme: "http"}, 64875: {Web: true, Scheme: "http", Title: "Ollama"},
		}}
		e := newEngine(t, w)
		got := look(t, e)
		if s := got[11434]; len(got) != 1 || !s.Live || len(s.OtherPorts) != len(listeners)-1 {
			t.Errorf("%s: %+v", name, got)
		}
	}

	// A helper remembered by mistake on a random port is dropped once it stops.
	w := &world{listeners: []scan.Listener{serve, {Port: 64875, PID: 30, Addrs: loopback, Command: "ollama runner"}}}
	e := newEngine(t, w)
	look(t, e)
	w.listeners = []scan.Listener{serve}
	if got := look(t, e); len(got) != 1 {
		t.Errorf("ghost left behind: %+v", got)
	}
}

func TestStack(t *testing.T) {
	for _, tt := range [][3]string{
		{"vite", "node /x/.bin/vite", "Vite"},
		{"server.js", "/opt/homebrew/bin/node server.js", "Node.js"},
		{"app.py", "/x/.venv/bin/python3.12 app.py", "Python"},
		{"radar", "/x/radar --port 1", ""},
	} {
		if got := stack(tt[0], tt[1]); got != tt[2] {
			t.Errorf("stack(%q, %q) = %q, want %q", tt[0], tt[1], got, tt[2])
		}
	}
}

func TestOwnPortIsRecognised(t *testing.T) {
	w := &world{listeners: []scan.Listener{{Port: 7117, PID: os.Getpid()}}}
	e := newEngine(t, w)
	if n := len(look(t, e)); n != 0 {
		t.Errorf("portlore lists itself: %d services", n)
	}
	if st, _ := e.Port(context.Background(), 7117); st.Status != "portlore" {
		t.Errorf("status = %+v", st)
	}
}

func TestRetryBackoff(t *testing.T) {
	now := time.Now()
	c := remember(cachedPage{}, probe.Page{}, now)
	if wait := c.next.Sub(now); wait != firstRetry {
		t.Errorf("first retry after %v", wait)
	}
	for range 20 {
		c = remember(c, probe.Page{}, now)
	}
	if wait := c.next.Sub(now); wait != maxBackoff {
		t.Errorf("retry capped at %v", wait)
	}
	if c = remember(c, probe.Page{Web: true}, now); c.failures != 0 {
		t.Error("success should reset the backoff")
	}
}
