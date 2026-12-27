package daemon

import (
	"fmt"
	"os"

	"github.com/ericdahl-dev/omarchy-wled/internal/push"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
)

// Syncer pushes one source with fixed settings and logs what happened.
type Syncer struct {
	src       source.Source
	settings  push.Settings
	pusher    push.Pusher
	lastError string // last failure logged, so retries do not repeat it
}

// NewSyncer returns a Syncer that has not pushed anything yet.
func NewSyncer(src source.Source, settings push.Settings) *Syncer {
	return &Syncer{src: src, settings: settings}
}

// Push sends the current color if the device does not show it yet.
// It logs a failure, unless it repeats the previous one, and returns it so the caller can retry.
func (s *Syncer) Push() error {
	res, err := s.pusher.Push(s.src, s.settings)
	if err != nil {
		if err.Error() != s.lastError {
			s.lastError = err.Error()
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		}
		return err
	}
	s.lastError = ""
	if !res.Sent {
		return nil
	}
	if res.Gradient {
		fmt.Printf("Updated WLED → gradient strip rgb%v…%v bri=%d sat=%.2f leds=%d\n",
			res.Colors[0], res.Colors[len(res.Colors)-1], s.settings.Brightness, s.settings.Saturation, len(res.Colors))
	} else {
		fmt.Printf("Updated WLED → rgb%v bri=%d sat=%.2f\n", res.Colors[0], s.settings.Brightness, s.settings.Saturation)
	}
	return nil
}
