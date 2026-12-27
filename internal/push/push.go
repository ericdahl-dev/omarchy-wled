// Package push gets the color of a source onto the LEDs and remembers what they show.
package push

import (
	"fmt"
	"slices"

	"github.com/ericdahl-dev/omarchy-wled/internal/color"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wallpaper"
	"github.com/ericdahl-dev/omarchy-wled/internal/wled"
)

// Settings says where to push and how to turn the source into LED colors.
type Settings struct {
	Address    string // WLED host or IP
	Brightness int    // 0–255
	Saturation float64

	Gradient       bool // one color per LED across the wallpaper; needs the wallpaper source
	GradientLEDs   int  // 0 = ask WLED
	GradientSample wallpaper.GradientSampleKind
	GradientRow    int // 0–100, for wallpaper.GradientSampleRow
}

// Result describes the colors of one push.
type Result struct {
	Colors   [][3]uint8 // one color, or one per LED for a gradient; empty if they could not be computed
	Gradient bool
	Sent     bool // false when the device already showed this, or on error
}

// shown is everything that decides what the LEDs look like.
type shown struct {
	brightness int
	gradient   bool
	colors     [][3]uint8
}

// Pusher pushes to one device at a time. The zero value is ready to use.
type Pusher struct {
	device *wled.Device
	last   *shown // nil when unknown
}

// Push reads src and sends its color, unless the device already shows it.
// When only sending failed, Result still holds the colors.
func (p *Pusher) Push(src source.Source, set Settings) (Result, error) {
	if p.device == nil || p.device.Address != set.Address {
		p.device = &wled.Device{Address: set.Address}
		p.last = nil
	}
	colors, err := p.colors(src, set)
	if err != nil {
		return Result{}, err
	}
	res := Result{Colors: colors, Gradient: set.Gradient}

	if l := p.last; l != nil && l.brightness == set.Brightness && l.gradient == set.Gradient && slices.Equal(l.colors, colors) {
		return res, nil
	}
	if set.Gradient {
		err = p.device.PostStrip(colors, set.Brightness)
	} else {
		err = p.device.PostSolid(colors[0], set.Brightness)
	}
	if err != nil {
		p.last = nil // the device may show anything, such as half a strip
		return res, err
	}
	p.last = &shown{brightness: set.Brightness, gradient: set.Gradient, colors: slices.Clone(colors)}
	res.Sent = true
	return res, nil
}

func (p *Pusher) colors(src source.Source, set Settings) ([][3]uint8, error) {
	var colors [][3]uint8
	if set.Gradient {
		if _, ok := src.(*source.WallpaperAverage); !ok {
			return nil, fmt.Errorf("gradient requires wallpaper source")
		}
		n := set.GradientLEDs
		if n <= 0 {
			var err error
			if n, err = p.device.LEDCount(); err != nil {
				return nil, err
			}
		}
		strip, err := wallpaper.ColumnStripForLEDCount(wallpaper.CurrentSymlink(), n, set.GradientSample, set.GradientRow)
		if err != nil {
			return nil, err
		}
		colors = strip
	} else {
		rgb, err := src.Read()
		if err != nil {
			return nil, err
		}
		colors = [][3]uint8{rgb}
	}
	for i := range colors {
		colors[i] = color.ScaleSaturation(colors[i], set.Saturation)
	}
	return colors, nil
}
