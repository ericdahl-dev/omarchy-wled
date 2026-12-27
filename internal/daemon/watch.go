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

// fileWatch follows a source by watching its WatchPaths().
type fileWatch struct {
	watcher *fsnotify.Watcher
	paths   []string
}

// watch follows the source with a file watcher. It returns an error when it cannot watch.
func (s *Syncer) watch(ctx context.Context) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("cannot create watcher: %w", err)
	}
	defer watcher.Close()
	w := &fileWatch{watcher: watcher, paths: s.src.WatchPaths()}
	if err := w.arm(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Watching %s for changes — Ctrl-C to stop\n", strings.Join(w.paths, ", "))
	return s.follow(ctx, w)
}

func (w *fileWatch) arm() error { return watchFolders(w.watcher, w.paths) }

func (w *fileWatch) wait(ctx context.Context, timeout <-chan time.Time) (bool, error) {
	for {
		select {
		case <-ctx.Done():
			return false, nil
		case <-timeout:
			return false, nil
		case event, ok := <-w.watcher.Events:
			if !ok {
				return false, errors.New("watcher stopped")
			}
			if slices.Contains(w.paths, filepath.Clean(event.Name)) {
				return true, nil
			}
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return false, errors.New("watcher stopped")
			}
			fmt.Fprintf(os.Stderr, "Watch error: %v\n", err)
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
