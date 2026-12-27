package daemon

import (
	"time"

	"github.com/ericdahl-dev/omarchy-wled/internal/source"
)

// PollFallback is the fsnotify alternative: it polls source.Sentinel() on a fixed interval.
type PollFallback struct {
	// TickInterval is the sleep between sentinel checks (default 1s if zero).
	TickInterval time.Duration
}

// Run blocks forever, calling PollTick every TickInterval, or after RetryInterval when it failed.
func (p *PollFallback) Run(wledIP string, brightness int, saturation float64, src source.Source, opts PushOptions) {
	iv := p.TickInterval
	if iv <= 0 {
		iv = time.Second
	}
	tracker := &DedupeTracker{}
	var previousSentinel string
	for {
		wait := iv
		if err := PollTick(wledIP, brightness, saturation, src, tracker, &previousSentinel, opts); err != nil {
			wait = max(iv, RetryInterval)
		}
		time.Sleep(wait)
	}
}

// RunSentinelPollLoop is the default poll fallback (1s interval).
func RunSentinelPollLoop(wledIP string, brightness int, saturation float64, src source.Source, opts PushOptions) {
	(&PollFallback{}).Run(wledIP, brightness, saturation, src, opts)
}
