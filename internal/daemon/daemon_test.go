package daemon_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ericdahl-dev/omarchy-wled/internal/daemon"
	"github.com/ericdahl-dev/omarchy-wled/internal/push"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wallpaper"
	"github.com/ericdahl-dev/omarchy-wled/internal/wledtest"
)

func init() { daemon.RetryInterval = 20 * time.Millisecond }

type steadySource struct{ dir string }

func (s *steadySource) Read() ([3]uint8, error)   { return [3]uint8{1, 2, 3}, nil }
func (s *steadySource) WatchDir() string          { return s.dir }
func (s *steadySource) IsTrigger(string) bool     { return false }
func (s *steadySource) Sentinel() (string, error) { return "same", nil }

func newSyncer(src source.Source, srv *wledtest.Server) *daemon.Syncer {
	return daemon.NewSyncer(src, push.Settings{Address: srv.Address, Brightness: 255, Saturation: 1})
}

func TestRunFsnotifyLoop_RetriesFailedPushWithoutAnEvent(t *testing.T) {
	srv := wledtest.Start(t, 0, 500, 500)
	s := newSyncer(&steadySource{dir: t.TempDir()}, srv)
	go func() { _ = daemon.RunFsnotifyLoop(s) }()
	srv.WantStatuses(t, 500, 500, 200)
}

func TestPollFallback_RetriesFailedPushWithoutAChange(t *testing.T) {
	srv := wledtest.Start(t, 0, 500, 500)
	poll := &daemon.PollFallback{TickInterval: 5 * time.Millisecond}
	go poll.Run(newSyncer(&steadySource{}, srv))
	srv.WantStatuses(t, 500, 500, 200)
}

func TestPollTick_NewSentinelWithSameColorSendsNothing(t *testing.T) {
	srv := wledtest.Start(t, 0)
	s := newSyncer(&steadySource{}, srv)
	if err := s.Push(); err != nil {
		t.Fatal(err)
	}
	last := "old"
	if err := daemon.PollTick(s, &last); err != nil {
		t.Fatal(err)
	}
	if last != "same" {
		t.Errorf("sentinel not recorded: %q", last)
	}
	if n := len(srv.Received()); n != 1 {
		t.Errorf("want only the first POST, got %d", n)
	}
}

func TestPollTick_UnreadableWallpaperGradientIsTriedAgain(t *testing.T) {
	dir := t.TempDir()
	img, link := filepath.Join(dir, "bg.webp"), filepath.Join(dir, "background")
	if err := os.WriteFile(img, []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(img, link); err != nil {
		t.Fatal(err)
	}
	wallpaper.AlternateSymlinkPath = link
	t.Cleanup(func() { wallpaper.AlternateSymlinkPath = "" })

	s := daemon.NewSyncer(&source.WallpaperAverage{}, push.Settings{Address: "127.0.0.1:1", Gradient: true, GradientLEDs: 4})
	var last string
	if err := daemon.PollTick(s, &last); err == nil || last != "" {
		t.Errorf("want an error and no recorded sentinel, got %v, %q", err, last)
	}
}
