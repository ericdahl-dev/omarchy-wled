package daemon_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericdahl-dev/omarchy-wled/internal/daemon"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/push"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wledtest"
)

func init() {
	daemon.RetryInterval = 20 * time.Millisecond
	daemon.PollInterval = 5 * time.Millisecond
}

// steadySource never changes color. It can only be polled when dir is missing.
type steadySource struct {
	dir   string
	state atomic.Value // the sentinel, a string
	reads atomic.Int32
}

func (s *steadySource) Read() ([3]uint8, error) {
	s.reads.Add(1)
	return [3]uint8{1, 2, 3}, nil
}
func (s *steadySource) ReadStrip(int) ([][3]uint8, error) { return nil, errors.New("one color only") }
func (s *steadySource) WatchPaths() []string              { return []string{filepath.Join(s.dir, "x")} }
func (s *steadySource) Sentinel() (string, error) {
	state, _ := s.state.Load().(string)
	return state, nil
}

func newSyncer(src source.Source, srv *wledtest.Server) *daemon.Syncer {
	return daemon.NewSyncer(src, push.Settings{Address: srv.Address, Brightness: 255, Saturation: 1})
}

// start runs s and stops it before the test ends.
func start(t *testing.T, s *daemon.Syncer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("Run did not stop")
		}
	})
}

func missingDir(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") }

func TestRun_RetriesFailedPushWithoutAChange(t *testing.T) {
	for name, dir := range map[string]string{"watching": t.TempDir(), "polling": missingDir(t)} {
		t.Run(name, func(t *testing.T) {
			srv := wledtest.Start(t, 0, 500, 500)
			start(t, newSyncer(&steadySource{dir: dir}, srv))
			srv.WantStatuses(t, 500, 500, 200)
		})
	}
}

func TestPolling_NewSentinelWithSameColorSendsNothing(t *testing.T) {
	srv := wledtest.Start(t, 0)
	src := &steadySource{dir: missingDir(t)}
	start(t, newSyncer(src, srv))
	srv.WantStatuses(t, 200)
	if n := src.reads.Load(); n != 1 {
		t.Fatalf("read %d times without a change, want 1", n)
	}
	src.state.Store("new")
	srv.WantStatuses(t)
	if n := src.reads.Load(); n != 2 {
		t.Errorf("read %d times after one change, want 2", n)
	}
}

// omarchyWithoutWatch makes the watcher fail on a real theme source: theme.name is in a missing folder.
func omarchyWithoutWatch(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	paths.Init()
	paths.ThemeNameFile = filepath.Join(paths.Home, "missing", "theme.name")
	write(t, paths.ColorsToml, accent("ff0000"))
}

func TestPolling_PushesWithoutThemeName(t *testing.T) {
	omarchyWithoutWatch(t)
	srv := wledtest.Start(t, 0)
	start(t, newSyncer(&source.ThemeEntry{TomlKey: "accent"}, srv))
	wantColor(t, srv, "ff0000")
}

func TestPolling_NoticesAChange(t *testing.T) {
	omarchyWithoutWatch(t)
	srv := wledtest.Start(t, 0)
	start(t, newSyncer(&source.ThemeEntry{TomlKey: "accent"}, srv))
	wantColor(t, srv, "ff0000")
	write(t, paths.ColorsToml, accent("00ff00")) // theme.name is still missing
	wantColor(t, srv, "00ff00")
	write(t, paths.ThemeNameFile, "two")
	write(t, paths.ColorsToml, accent("0000ff"))
	wantColor(t, srv, "0000ff")
}

func TestRun_SwitchesToPollingWhenWatchingStops(t *testing.T) {
	srv := watchTheme(t, "ff0000")
	old := filepath.Dir(paths.ThemeNameFile)
	moved := old + "-moved"
	write(t, paths.ColorsToml, accent("00ff00"))
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond) // the watch is renewed and fails
	if err := os.Rename(moved, old); err != nil {
		t.Fatal(err)
	}
	wantColor(t, srv, "00ff00")
	write(t, paths.ColorsToml, accent("0000ff"))
	wantColor(t, srv, "0000ff")
}
