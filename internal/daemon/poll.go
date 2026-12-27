package daemon

import (
	"context"
	"time"

	"github.com/ericdahl-dev/omarchy-wled/internal/source"
)

// pollFallback follows a source by comparing its Sentinel() every PollInterval.
type pollFallback struct {
	src  source.Source
	last string
}

func (p *pollFallback) arm() error {
	p.last = p.sentinel()
	return nil
}

func (p *pollFallback) wait(ctx context.Context, timeout <-chan time.Time) (bool, error) {
	tick := time.NewTicker(PollInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, nil
		case <-timeout:
			return false, nil
		case <-tick.C:
			if p.sentinel() != p.last {
				return true, nil
			}
		}
	}
}

// sentinel treats an unreadable source as one more state, so that it is noticed when that ends.
// The push reports what is wrong.
func (p *pollFallback) sentinel() string {
	now, err := p.src.Sentinel()
	if err != nil {
		return "error: " + err.Error()
	}
	return now
}
