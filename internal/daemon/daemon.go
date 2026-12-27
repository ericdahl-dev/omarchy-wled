// Package daemon keeps a WLED device in sync with a color source: watch, retry, and poll fallback.
package daemon

import (
	"context"
	"fmt"
	"os"
	"time"
)

// Intervals; tests shorten them.
var (
	// RetryInterval is how long to wait before trying a failed push again.
	RetryInterval = 30 * time.Second
	// PollInterval is the time between two looks at the source when watching does not work.
	PollInterval = time.Second
)

// settleTime is how long to wait after a change, so that one theme switch is one push.
const settleTime = 200 * time.Millisecond

// follower notices changes of a source.
type follower interface {
	// arm is called before each push. Changes from then on are noticed; earlier ones are read by the push.
	arm() error
	// wait returns true after a change, or false when timeout fires or ctx is done.
	// An error means this follower cannot go on.
	wait(ctx context.Context, timeout <-chan time.Time) (bool, error)
}

// Run pushes now and after every change of the source, until ctx is done.
// A failed push is tried again every RetryInterval. It polls the source when watching files does not work.
func (s *Syncer) Run(ctx context.Context) {
	err := s.watch(ctx)
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "Watch failed: %v — falling back to polling\n", err)
	_ = s.follow(ctx, &pollFallback{src: s.src}) // polling does not fail
}

// follow is the one loop behind watching and polling. It returns nil when ctx is done.
func (s *Syncer) follow(ctx context.Context, f follower) error {
	for {
		if err := f.arm(); err != nil {
			return err
		}
		var retry <-chan time.Time // nil, so never ready, unless the push failed
		if err := s.Push(); err != nil {
			retry = time.After(RetryInterval)
		}
		changed, err := f.wait(ctx, retry)
		for settled := time.After(settleTime); changed && err == nil; {
			changed, err = f.wait(ctx, settled)
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
	}
}
