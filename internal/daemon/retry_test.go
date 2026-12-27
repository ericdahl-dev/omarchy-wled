package daemon_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ericdahl-dev/omarchy-wled/internal/daemon"
	"github.com/ericdahl-dev/omarchy-wled/internal/wled"
)

func init() { daemon.RetryInterval = 20 * time.Millisecond }

// flakyWLED answers each POST with the next status in replies, then 200, and reports every POST.
func flakyWLED(t *testing.T, replies ...int) <-chan int {
	t.Helper()
	posts := make(chan int, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := http.StatusOK
		if len(replies) > 0 {
			status, replies = replies[0], replies[1:]
		}
		w.WriteHeader(status)
		posts <- status
	}))
	orig := wled.TestStatePostURL
	wled.TestStatePostURL = srv.URL + "/json/state"
	t.Cleanup(func() {
		srv.Close()
		wled.TestStatePostURL = orig
	})
	return posts
}

func wantPosts(t *testing.T, posts <-chan int, want ...int) {
	t.Helper()
	for i, status := range want {
		select {
		case got := <-posts:
			if got != status {
				t.Fatalf("POST %d: got %d, want %d", i+1, got, status)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("POST %d never came", i+1)
		}
	}
	select {
	case got := <-posts:
		t.Fatalf("unexpected extra POST (%d)", got)
	case <-time.After(300 * time.Millisecond):
	}
}

type steadySource struct{ dir string }

func (s *steadySource) Read() ([3]uint8, error)   { return [3]uint8{1, 2, 3}, nil }
func (s *steadySource) WatchDir() string          { return s.dir }
func (s *steadySource) IsTrigger(string) bool     { return false }
func (s *steadySource) Sentinel() (string, error) { return "same", nil }

func TestDeliverPreparedColors_FailedPostIsNotDeduped(t *testing.T) {
	posts := flakyWLED(t, 200, 500, 200, 500, 200)
	tr := &daemon.DedupeTracker{}
	old := daemon.PreparedColors{Solid: [3]uint8{9, 9, 9}}
	solid := daemon.PreparedColors{Solid: [3]uint8{1, 2, 3}}
	strip := daemon.PreparedColors{IsGradient: true, Gradient: [][3]uint8{{1, 2, 3}, {4, 5, 6}}, LEDCount: 2}
	// After a failure the device may show anything, so even the last good color is sent again.
	for i, prep := range []daemon.PreparedColors{old, solid, old, strip, strip, strip} {
		err := daemon.DeliverPreparedColors("ignored", 255, 1.0, tr, prep, false, false)
		if failed := err != nil; failed != (i == 1 || i == 3) {
			t.Fatalf("delivery %d: err = %v", i+1, err)
		}
	}
	wantPosts(t, posts, 200, 500, 200, 500, 200)
}

func TestRunFsnotifyLoop_RetriesFailedPushWithoutAnEvent(t *testing.T) {
	posts := flakyWLED(t, 500, 500)
	go func() {
		_ = daemon.RunFsnotifyLoop("ignored", 255, 1.0, &steadySource{dir: t.TempDir()}, daemon.PushOptions{})
	}()
	wantPosts(t, posts, 500, 500, 200)
}

func TestPollFallback_RetriesFailedPushWithoutAChange(t *testing.T) {
	posts := flakyWLED(t, 500, 500)
	poll := &daemon.PollFallback{TickInterval: 5 * time.Millisecond}
	go poll.Run("ignored", 255, 1.0, &steadySource{}, daemon.PushOptions{})
	wantPosts(t, posts, 500, 500, 200)
}
