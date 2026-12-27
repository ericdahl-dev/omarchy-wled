package daemon

import "time"

// PollFallback is the fsnotify alternative: it polls source.Sentinel() on a fixed interval.
type PollFallback struct {
	// TickInterval is the sleep between sentinel checks (default 1s if zero).
	TickInterval time.Duration
}

// Run blocks forever, calling PollTick every TickInterval, or after RetryInterval when it failed.
func (p *PollFallback) Run(s *Syncer) {
	iv := p.TickInterval
	if iv <= 0 {
		iv = time.Second
	}
	var previousSentinel string
	for {
		wait := iv
		if err := PollTick(s, &previousSentinel); err != nil {
			wait = max(iv, RetryInterval)
		}
		time.Sleep(wait)
	}
}

// RunSentinelPollLoop is the default poll fallback (1s interval).
func RunSentinelPollLoop(s *Syncer) {
	(&PollFallback{}).Run(s)
}
