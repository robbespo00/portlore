// Package cli implements the portlore command.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/robbespo00/portlore/internal/docker"
	"github.com/robbespo00/portlore/internal/engine"
	"github.com/robbespo00/portlore/internal/probe"
	"github.com/robbespo00/portlore/internal/scan"
	"github.com/robbespo00/portlore/internal/server"
	"github.com/robbespo00/portlore/internal/store"
)

const (
	defaultPort = 7117
	scanEvery   = 10 * time.Second
)

const usage = `portlore is a home page for your localhost.

Usage:
  portlore start            run the dashboard now and at every login
  portlore stop             stop it, and do not run it at login
  portlore status           say whether it is running
  portlore serve            run it in this terminal instead

  portlore ls               list what is running, and what usually is
  portlore which <port>     say what is on a port
  portlore free [port]      print the next free port (from 3000 by default)
  portlore open             open the dashboard, http://localhost:7117
  portlore open <port|name> open a service in the browser
  portlore version          print the version
  portlore help [command]   print this, or how to use one command
`

// about explains each command in "portlore help <command>".
var about = map[string]string{
	"start": `Runs the dashboard in the background, now and at every login. Run it again to
change its options.

  portlore start
  portlore start --port 9000`,
	"stop":   `Stops the dashboard, and does not start it at login. Its memory is kept.`,
	"status": `Says whether the dashboard is running, and which version. Fails if it is not.`,
	"serve":  `Runs the dashboard in this terminal, until you press Ctrl+C.`,
	"ls": `Lists the projects that are running, and the ones that are asleep.

  portlore ls
  portlore ls --all
  portlore ls --json`,
	"which": `Says what is on a port, or what usually is.

  portlore which 8000`,
	"free": `Prints the first port, from the given one up, that is not in use and does not
belong to a project that is asleep.

  portlore free 8000
  PORT=$(portlore free 8000) npm run dev`,
	"open": `Opens the dashboard, or the service with that port or name, in the browser. Part
of a name is enough.

  portlore open
  portlore open 8000
  portlore open notes`,
}

// app carries what commands need, so tests can replace it.
type app struct {
	out, err io.Writer
	version  string
	memory   string // path of the memory file
	home     string
	openURL  func(string) error
}

var errUsage = errors.New("usage")

// Main runs the command line in args and returns the exit code.
func Main(ctx context.Context, args []string, version string) int {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portlore:", err)
		return 1
	}
	memory := os.Getenv("PORTLORE_MEMORY")
	if memory == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, "portlore:", err)
			return 1
		}
		memory = filepath.Join(config, "portlore", "memory.json")
	}
	a := &app{out: os.Stdout, err: os.Stderr, version: version, memory: memory, home: home, openURL: openURL}
	switch err := a.run(ctx, args); {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	case errors.Is(err, errStopped):
		return 1 // already said
	default:
		fmt.Fprintln(os.Stderr, "portlore:", err)
		return 1
	}
}

func (a *app) run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(a.out, usage)
		return nil
	}
	commands := map[string]func(context.Context, []string) error{
		"start": a.start, "stop": a.stop, "status": a.status, "serve": a.serve,
		"ls": a.list, "which": a.which, "free": a.free, "open": a.open,
	}
	switch name := args[0]; name {
	case "version", "--version", "-v":
		fmt.Fprintln(a.out, "portlore", a.version)
		return nil
	case "help", "--help", "-h":
		if len(args) == 1 {
			fmt.Fprint(a.out, usage)
			return nil
		}
		command, ok := commands[args[1]]
		if !ok {
			return a.unknown(args[1])
		}
		a.err = a.out // this help was asked for, so it is not an error
		return command(ctx, []string{"-h"})
	default:
		command, ok := commands[name]
		if !ok {
			return a.unknown(name)
		}
		return command(ctx, args[1:])
	}
}

func (a *app) unknown(command string) error {
	fmt.Fprintf(a.err, "portlore: unknown command %q\n\n%s", command, usage)
	return errUsage
}

func (a *app) flags(name, arguments string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.err)
	fs.Usage = func() {
		line := strings.TrimSpace(fmt.Sprintf("portlore %s [options] %s", name, arguments))
		fmt.Fprintf(a.err, "Usage: %s\n\n%s\n\nOptions:\n", line, about[name])
		fs.PrintDefaults()
	}
	return fs
}

func parse(fs *flag.FlagSet, args []string, maxArgs int) error {
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		return err
	} else if err != nil {
		return errUsage // the flag package already explained
	}
	if fs.NArg() > maxArgs {
		fs.Usage()
		return errUsage
	}
	return nil
}

type hostList []string

func (h *hostList) String() string     { return strings.Join(*h, ",") }
func (h *hostList) Set(s string) error { *h = append(*h, s); return nil }

type serveOptions struct {
	port       int
	listen     string
	allowHosts hostList
	managed    bool
}

func (a *app) serveOptions(name string, args []string) (serveOptions, error) {
	var o serveOptions
	fs := a.flags(name, "")
	fs.IntVar(&o.port, "port", defaultPort, "`port` for the dashboard")
	fs.StringVar(&o.listen, "listen", "127.0.0.1", "`address` to listen on besides localhost; anything but loopback lets\nothers on that network see your projects, without a password")
	fs.Var(&o.allowHosts, "allow-host", "extra host `name` to answer to, such as a Tailscale name (repeatable)")
	if name == "serve" {
		fs.BoolVar(&o.managed, "managed", false, "exit when portlore is upgraded, so that whatever keeps it\nrunning starts the new version (used by \"portlore start\")")
	}
	return o, parse(fs, args, 0)
}

func (a *app) newEngine() (*engine.Engine, error) {
	memory, warning, err := store.Open(a.memory)
	if err != nil {
		return nil, err
	}
	if warning != "" {
		fmt.Fprintln(a.err, "portlore:", warning)
	}
	return &engine.Engine{
		Scanner:    scan.New(),
		Containers: docker.New(),
		Prober:     probe.Prober{UserAgent: "portlore/" + a.version},
		Store:      memory,
		Home:       a.home,
	}, nil
}

func (a *app) serve(ctx context.Context, args []string) error {
	o, err := a.serveOptions("serve", args)
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		return errors.New("lsof is required; install it with your package manager")
	}
	listeners, err := listen(o.listen, o.port)
	if err != nil {
		if _, _, ok := a.daemon(ctx, o.port); ok {
			return fmt.Errorf("already running at http://localhost:%d", o.port)
		}
		return fmt.Errorf("%w (choose another port with --port)", err)
	}
	e, err := a.newEngine()
	if err != nil {
		return err
	}
	if ip := net.ParseIP(o.listen); ip == nil || !ip.IsLoopback() {
		slog.Warn("the dashboard has no password and is reachable from your network", "listen", o.listen)
	}
	slog.Info("portlore is running", "url", fmt.Sprintf("http://localhost:%d", o.port), "memory", a.memory)

	if o.managed {
		var upgraded context.CancelFunc
		ctx, upgraded = context.WithCancel(ctx)
		go watchExecutable(ctx, upgraded)
	}
	go e.Watch(ctx, scanEvery, func(err error) { slog.Error("scan failed", "err", err) })

	srv := &http.Server{
		Handler:           server.New(e, a.version, o.allowHosts),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       time.Minute,
	}
	served := make(chan error, len(listeners))
	for _, ln := range listeners {
		go func() { served <- srv.Serve(ln) }()
	}
	select {
	case err = <-served:
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = srv.Shutdown(stop)
	}
	return errors.Join(err, e.Store.Flush(time.Now(), true))
}

// listen opens address, and loopback too, so that localhost and the other
// commands keep working when the dashboard is shared on a network.
func listen(address string, port int) ([]net.Listener, error) {
	hosts := []string{"127.0.0.1"}
	if ip := net.ParseIP(address); ip != nil && ip.IsUnspecified() {
		hosts = []string{address}
	} else if address != "127.0.0.1" && address != "localhost" {
		hosts = append(hosts, address)
	}
	var listeners []net.Listener
	for _, host := range hosts {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			for _, open := range listeners {
				open.Close()
			}
			return nil, err
		}
		listeners = append(listeners, ln)
	}
	return listeners, nil
}

// source is what the read commands need: the running dashboard if there is
// one, otherwise a scan made on the spot.
type source interface {
	Snapshot(ctx context.Context, maxAge time.Duration) (engine.Snapshot, error)
	Port(ctx context.Context, port int) (engine.PortStatus, error)
	NextFree(ctx context.Context, start int) (int, error)
}

func (a *app) source(ctx context.Context, port int) (source, error) {
	if c, _, ok := a.daemon(ctx, port); ok {
		return c, nil
	}
	return a.newEngine()
}

func (a *app) daemon(ctx context.Context, port int) (*client, server.Health, bool) {
	c := &client{base: fmt.Sprintf("http://127.0.0.1:%d", port), http: &http.Client{
		Timeout: 15 * time.Second, Transport: &http.Transport{},
	}}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var h server.Health
	err := c.get(ctx, "/api/health", &h)
	return c, h, err == nil && h.App == server.AppName
}

func dashboardFlag(fs *flag.FlagSet) *int {
	return fs.Int("port", defaultPort, "`port` of the running dashboard")
}

func (a *app) list(ctx context.Context, args []string) error {
	fs := a.flags("ls", "")
	port := dashboardFlag(fs)
	all := fs.Bool("all", false, "include system services and desktop apps")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	src, err := a.source(ctx, *port)
	if err != nil {
		return err
	}
	snapshot, err := src.Snapshot(ctx, 0)
	if err != nil {
		return err
	}
	services := snapshot.Services[:0:0]
	for _, s := range snapshot.Services {
		if *all || s.Remembered || s.Kind == engine.KindProject {
			services = append(services, s)
		}
	}
	if *asJSON {
		enc := json.NewEncoder(a.out)
		enc.SetIndent("", "  ")
		return enc.Encode(services)
	}
	if len(services) == 0 {
		fmt.Fprintln(a.out, "Nothing is running. Start a dev server and try again.")
		return nil
	}
	w := tabwriter.NewWriter(a.out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "PORT\tSTATE\tNAME\tSTACK\tFOLDER")
	for _, s := range services {
		state := "running"
		if !s.Live {
			state = "asleep " + ago(time.Since(s.LastSeen))
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\n", s.Port, state, dash(s.Name), dash(s.Stack), dash(s.Dir))
	}
	return w.Flush()
}

func (a *app) which(ctx context.Context, args []string) error {
	fs := a.flags("which", "<port>")
	dashboard := dashboardFlag(fs)
	if err := parse(fs, args, 1); err != nil {
		return err
	}
	port, err := strconv.Atoi(fs.Arg(0))
	if err != nil {
		fs.Usage()
		return errUsage
	}
	src, err := a.source(ctx, *dashboard)
	if err != nil {
		return err
	}
	status, err := src.Port(ctx, port)
	if err != nil {
		return err
	}
	switch s := status.Service; status.Status {
	case "live":
		fmt.Fprintf(a.out, "%d is %s, pid %d\n", port, s.Name, s.PID)
	case "remembered":
		fmt.Fprintf(a.out, "%d is not in use, but %s usually runs there\n", port, s.Name)
	case "portlore":
		fmt.Fprintf(a.out, "%d is this dashboard\n", port)
	case "busy":
		fmt.Fprintf(a.out, "%d is in use by a process portlore cannot identify, perhaps another user's\n", port)
	default:
		fmt.Fprintf(a.out, "%d is free\n", port)
		return nil
	}
	if status.Service == nil {
		return nil
	}
	for _, line := range [][2]string{
		{"folder", status.Service.Dir}, {"started with", status.Service.Command}, {"note", status.Service.Note},
	} {
		if line[1] != "" {
			fmt.Fprintf(a.out, "  %-13s %s\n", line[0], line[1])
		}
	}
	return nil
}

func (a *app) free(ctx context.Context, args []string) error {
	fs := a.flags("free", "[port]")
	dashboard := dashboardFlag(fs)
	if err := parse(fs, args, 1); err != nil {
		return err
	}
	start := 3000
	if fs.NArg() == 1 {
		n, err := strconv.Atoi(fs.Arg(0))
		if err != nil {
			fs.Usage()
			return errUsage
		}
		start = n
	}
	src, err := a.source(ctx, *dashboard)
	if err != nil {
		return err
	}
	port, err := src.NextFree(ctx, start)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.out, port)
	return nil
}

func (a *app) open(ctx context.Context, args []string) error {
	fs := a.flags("open", "[port|name]")
	dashboard := dashboardFlag(fs)
	if err := parse(fs, args, 1); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return a.openURL(fmt.Sprintf("http://localhost:%d", *dashboard))
	}
	src, err := a.source(ctx, *dashboard)
	if err != nil {
		return err
	}
	snapshot, err := src.Snapshot(ctx, 0)
	if err != nil {
		return err
	}
	s, err := match(snapshot.Services, fs.Arg(0))
	if err != nil {
		return err
	}
	return a.openURL(s.URL)
}

// match finds the live web service meant by query: a port, an exact name, or
// an unambiguous part of a name.
func match(services []engine.Service, query string) (engine.Service, error) {
	var partial []engine.Service
	for _, s := range services {
		if s.URL == "" {
			continue
		}
		if strconv.Itoa(s.Port) == query || strings.EqualFold(s.Name, query) {
			return s, nil
		}
		if strings.Contains(strings.ToLower(s.Name), strings.ToLower(query)) {
			partial = append(partial, s)
		}
	}
	switch len(partial) {
	case 0:
		return engine.Service{}, fmt.Errorf("no running web service matches %q", query)
	case 1:
		return partial[0], nil
	}
	names := make([]string, len(partial))
	for i, s := range partial {
		names[i] = fmt.Sprintf("%s (%d)", s.Name, s.Port)
	}
	return engine.Service{}, fmt.Errorf("%q could be %s", query, strings.Join(names, ", "))
}

func openURL(url string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, url).Run()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
