// Package daemon keeps a WLED device in sync with a color source: watch, retry, and poll fallback.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// RetryInterval is how long to wait before trying a failed push again (tests shorten it).
var RetryInterval = 30 * time.Second

// settleTime is how long to wait after a change, so that one theme switch is one push.
const settleTime = 200 * time.Millisecond

// RunFsnotifyLoop pushes now and whenever one of the source's WatchPaths() changes, until ctx is done.
// A failed push is tried again every RetryInterval until it works.
// It returns an error when it cannot watch.
func RunFsnotifyLoop(ctx context.Context, s *Syncer) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("cannot create watcher: %w", err)
	}
	defer watcher.Close()

	watched := s.src.WatchPaths()
	var settled, retry <-chan time.Time // nil, so never ready, unless something is due
	sync := func() error {
		settled, retry = nil, nil
		// Watch first: a change after this gives an event, a change before it is read by the push.
		if err := watchFolders(watcher, watched); err != nil {
			return err
		}
		if err := s.Push(); err != nil {
			retry = time.After(RetryInterval)
		}
		return nil
	}
	if err := sync(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Watching %s for changes — Ctrl-C to stop\n", strings.Join(watched, ", "))

	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			if settled == nil && slices.Contains(watched, filepath.Clean(event.Name)) {
				settled = time.After(settleTime)
			}
		case <-settled:
			if err := sync(); err != nil {
				return err
			}
		case <-retry:
			if err := sync(); err != nil {
				return err
			}
		case watchErr, ok := <-watcher.Errors:
			if !ok {
				return nil
			}
			fmt.Fprintf(os.Stderr, "Watch error: %v\n", watchErr)
		}
	}
}

// watchFolders watches the folder of every path; watching a file itself would lose it when it is replaced.
// A folder that is in watched may be missing or replaced: its own parent folder reports that.
func watchFolders(w *fsnotify.Watcher, watched []string) error {
	for _, path := range watched {
		dir := filepath.Dir(path)
		replaceable := slices.Contains(watched, dir)
		if replaceable {
			_ = w.Remove(dir) // it may still follow the old folder; an error means it was not watched
		}
		if err := w.Add(dir); err != nil && !(replaceable && errors.Is(err, fs.ErrNotExist)) {
			return fmt.Errorf("cannot watch %s: %w", dir, err)
		}
	}
	return nil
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
