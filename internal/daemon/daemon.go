// Package daemon wires Omarchy color sources to WLED pushes: dedupe, watch, and poll fallback.
package daemon

import (
	"fmt"
	"os"
	"time"

	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wallpaper"
	"github.com/fsnotify/fsnotify"
)

// RetryInterval is how long to wait before trying a failed push again (tests shorten it).
var RetryInterval = 30 * time.Second

// PushOptions carries behavior beyond “what color”: spatial gradient strip length, etc.
type PushOptions struct {
	WallpaperGradientStrip bool
	GradientLEDCountOrZero int // 0 → query WLED /json/info
	GradientSample         wallpaper.GradientSampleKind
	GradientRowPercent     int // 0–100 when GradientSampleRow
}

type gradientStripSnapshot struct {
	colors [][3]uint8
}

func dupGradientColors(src [][3]uint8) [][3]uint8 {
	out := make([][3]uint8, len(src))
	copy(out, src)
	return out
}

func gradientSlicesEqual(a, b [][3]uint8) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// DedupeTracker skips HTTP when the last push already matched (solid or full strip).
type DedupeTracker struct {
	lastSolid    *[3]uint8
	lastGradient *gradientStripSnapshot
	lastError    string // last failure logged, so retries do not repeat it
}

// Forget makes the next push go out. After a failed POST the device may show anything.
func (t *DedupeTracker) Forget() {
	t.lastSolid = nil
	t.lastGradient = nil
}

func (t *DedupeTracker) ShouldSendSolid(rgb [3]uint8) bool {
	if t.lastGradient != nil {
		return true
	}
	if t.lastSolid == nil {
		return true
	}
	return *t.lastSolid != rgb
}

func (t *DedupeTracker) MarkSolidSent(rgb [3]uint8) {
	c := rgb
	t.lastSolid = &c
	t.lastGradient = nil
}

func (t *DedupeTracker) ShouldSendGradient(colors [][3]uint8) bool {
	if t.lastSolid != nil {
		return true
	}
	if t.lastGradient == nil {
		return true
	}
	return !gradientSlicesEqual(t.lastGradient.colors, colors)
}

func (t *DedupeTracker) MarkGradientSent(colors [][3]uint8) {
	t.lastGradient = &gradientStripSnapshot{colors: dupGradientColors(colors)}
	t.lastSolid = nil
}

// RunFsnotifyLoop watches src.WatchDir() and pushes after debounce when IsTrigger matches.
// A failed push is tried again every RetryInterval until it works.
func RunFsnotifyLoop(wledIP string, brightness int, saturation float64, src source.Source, opts PushOptions) error {
	tracker := &DedupeTracker{}
	var retry <-chan time.Time // nil, so never ready, unless the last push failed
	push := func() {
		retry = nil
		if err := PushCurrentColorIfChanged(src, tracker, wledIP, brightness, saturation, opts); err != nil {
			retry = time.After(RetryInterval)
		}
	}
	push()

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("cannot create watcher: %w", err)
	}
	defer watcher.Close()

	watchDirectory := src.WatchDir()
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
			if src.IsTrigger(event.Name) {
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
func PollTick(wledIP string, brightness int, saturation float64, src source.Source, tracker *DedupeTracker, previousSentinel *string, opts PushOptions) error {
	currentSentinel, err := src.Sentinel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return err
	}
	if currentSentinel == *previousSentinel {
		return nil
	}
	time.Sleep(200 * time.Millisecond)
	if err := PushCurrentColorIfChanged(src, tracker, wledIP, brightness, saturation, opts); err != nil {
		return err
	}
	*previousSentinel = currentSentinel
	return nil
}
