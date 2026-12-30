package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/robbespo00/portlore/internal/ports"
	"github.com/robbespo00/portlore/internal/server"
	"github.com/robbespo00/portlore/internal/service"
)

// errStopped makes "portlore status" fail, for scripts, without a message.
var errStopped = errors.New("not running")

const (
	startTimeout = 15 * time.Second
	stopTimeout  = 5 * time.Second
	upgradeCheck = 5 * time.Second
)

func (a *app) start(ctx context.Context, args []string) error {
	o, err := a.serveOptions("start", args)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if strings.Contains(exe, "go-build") {
		return errors.New("this is a temporary build from \"go run\"; use \"portlore serve\", or build it first with \"go install ./cmd/portlore\"")
	}
	if !service.Registered() {
		if _, _, ok := a.daemon(ctx, o.port); ok {
			return errors.New("portlore is already running, started by hand; end it with \"portlore stop\" first")
		}
		if !ports.Bindable(o.port) {
			return fmt.Errorf("port %d is used by something else; choose another with --port", o.port)
		}
	}

	serve := []string{"serve", "--managed", "--port", strconv.Itoa(o.port), "--listen", o.listen}
	for _, h := range o.allowHosts {
		serve = append(serve, "--allow-host", h)
	}
	if err := service.Start(exe, serve); err != nil {
		return err
	}
	if _, ok := a.await(ctx, o.port, true, startTimeout); !ok {
		return fmt.Errorf("portlore was started but does not answer; see %s", service.LogHint())
	}
	fmt.Fprintf(a.out, "portlore is running at http://localhost:%d, now and at every login.\n", o.port)
	return nil
}

func (a *app) stop(ctx context.Context, args []string) error {
	fs := a.flags("stop", "")
	port := dashboardFlag(fs)
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	registered, patience := service.Registered(), time.Duration(0)
	if registered {
		patience = stopTimeout
		if err := service.Stop(); err != nil {
			return err
		}
	}
	// What still answers was started by hand, perhaps in a forgotten terminal.
	health, stopped := a.await(ctx, *port, false, patience)
	if !stopped {
		if health.PID <= 1 {
			return errors.New("an older portlore is still running; end it from its terminal")
		}
		if err := syscall.Kill(health.PID, syscall.SIGTERM); err != nil {
			return fmt.Errorf("stopping process %d: %w", health.PID, err)
		}
		if _, stopped = a.await(ctx, *port, false, stopTimeout); !stopped {
			return fmt.Errorf("process %d did not stop", health.PID)
		}
	} else if !registered {
		fmt.Fprintln(a.out, "portlore was not running.")
		return nil
	}
	fmt.Fprintln(a.out, "portlore is stopped. It keeps its memory for next time.")
	return nil
}

func (a *app) status(ctx context.Context, args []string) error {
	fs := a.flags("status", "")
	port := dashboardFlag(fs)
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	_, health, running := a.daemon(ctx, *port)
	registered := service.Registered()
	switch {
	case running && registered:
		fmt.Fprintf(a.out, "portlore %s is running at http://localhost:%d, and starts at login.\n", health.Version, *port)
	case running:
		fmt.Fprintf(a.out, "portlore %s is running at http://localhost:%d, started by hand.\n", health.Version, *port)
	case registered:
		fmt.Fprintf(a.out, "portlore starts at login, but does not answer on port %d. If you did not choose another port, see %s\n", *port, service.LogHint())
		return errStopped
	default:
		fmt.Fprintln(a.out, "portlore is stopped. Run it with: portlore start")
		return errStopped
	}
	return nil
}

// await polls until the dashboard answers, or until it no longer does. It
// returns the last health report, and whether the wait succeeded.
func (a *app) await(ctx context.Context, port int, running bool, timeout time.Duration) (server.Health, bool) {
	deadline := time.Now().Add(timeout)
	for {
		_, health, ok := a.daemon(ctx, port)
		if ok == running {
			return health, true
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return health, false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// watchExecutable calls upgraded once another build has taken the place of
// the running one.
func watchExecutable(ctx context.Context, upgraded func()) {
	path, err := os.Executable()
	if err != nil {
		return
	}
	watchFile(ctx, path, upgradeCheck, func() {
		slog.Info("portlore was upgraded; restarting")
		upgraded()
	})
}

func watchFile(ctx context.Context, path string, every time.Duration, changed func()) {
	first, err := os.Stat(path)
	if err != nil {
		return
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	last := first
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		now, err := os.Stat(path)
		if err != nil {
			continue // in the middle of an upgrade
		}
		// Seen twice in a row, so that it is not still being written.
		if !sameBuild(first, now) && sameBuild(last, now) {
			changed()
			return
		}
		last = now
	}
}

func sameBuild(a, b os.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}
