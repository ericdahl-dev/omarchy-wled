// Package daemon keeps a WLED device in sync with a color source: watch, retry, and poll fallback.
package daemon

import (
	"fmt"
	"os"
	"time"

	"github.com/fsnotify/fsnotify"
)

// RetryInterval is how long to wait before trying a failed push again (tests shorten it).
var RetryInterval = 30 * time.Second

// RunFsnotifyLoop watches the source's WatchDir() and pushes after debounce when IsTrigger matches.
// A failed push is tried again every RetryInterval until it works.
func RunFsnotifyLoop(s *Syncer) error {
	var retry <-chan time.Time // nil, so never ready, unless the last push failed
	push := func() {
		retry = nil
		if err := s.Push(); err != nil {
			retry = time.After(RetryInterval)
		}
	}
	push()

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("cannot create watcher: %w", err)
	}
	defer watcher.Close()

	watchDirectory := s.src.WatchDir()
	if err := watcher.Add(watchDirectory); err != nil {
		return fmt.Errorf("cannot watch %s: %w", watchDirectory, err)
	}

	fmt.Fprintf(os.Stderr, "Watching %s for changes — Ctrl-C to stop\n", watchDirectory)

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			if s.src.IsTrigger(event.Name) {
				time.Sleep(200 * time.Millisecond)
				push()
			}
		case <-retry:
			push()
		case watchErr, ok := <-watcher.Errors:
			if !ok {
				return nil
			}
			fmt.Fprintf(os.Stderr, "Watch error: %v\n", watchErr)
		}
	}
}

// PollTick pushes when Sentinel() changes; used by the polling loop and tests.
// On failure it leaves previousSentinel alone, so the next tick tries again.
func PollTick(s *Syncer, previousSentinel *string) error {
	currentSentinel, err := s.src.Sentinel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return err
	}
	if currentSentinel == *previousSentinel {
		return nil
	}
	time.Sleep(200 * time.Millisecond)
	if err := s.Push(); err != nil {
		return err
	}
	*previousSentinel = currentSentinel
	return nil
}
