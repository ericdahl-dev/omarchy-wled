// Package config owns the user's settings: keys, defaults, rules, and the config.toml file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// AutoSaturation means "use the default for the source" (ADR-0004).
const AutoSaturation = -1

// Settings are the user's choices. CLI flags and the TUI form change them after Load.
type Settings struct {
	IP             string
	Source         string  // accent, fg or bg
	Brightness     int     // 0–255
	Saturation     float64 // multiplier, or AutoSaturation
	Gradient       bool    // only has an effect with source bg; see UseGradient
	GradientLEDs   int     // 0 = ask WLED
	GradientSample string  // average or row
	GradientRow    int     // 0–100, for sample row
}

// Default returns the settings used when nothing is configured.
func Default() Settings {
	return Settings{
		Source:         "accent",
		Brightness:     255,
		Saturation:     AutoSaturation,
		GradientSample: "average",
		GradientRow:    50,
	}
}

// EffectiveSaturation resolves AutoSaturation for the current source.
func (s Settings) EffectiveSaturation() float64 {
	if s.Saturation != AutoSaturation {
		return s.Saturation
	}
	if s.Source == "accent" {
		return 1.2
	}
	return 1.0
}

// UseGradient reports whether to push a gradient. Only the wallpaper has one.
func (s Settings) UseGradient() bool { return s.Gradient && s.Source == "bg" }

// field ties one config.toml key to its setting and its rule.
type field struct {
	key   string
	parse func(s *Settings, v string) error
	check func(s *Settings) error
}

var fields = []field{
	{"ip",
		func(s *Settings, v string) error { s.IP = v; return nil },
		func(s *Settings) error { return nil }},
	{"source",
		func(s *Settings, v string) error { s.Source = v; return nil },
		func(s *Settings) error {
			if s.Source == "foreground" {
				s.Source = "fg"
			}
			return oneOf(s.Source, "accent", "fg", "bg")
		}},
	{"brightness",
		func(s *Settings, v string) error { return parseInt(&s.Brightness, v) },
		func(s *Settings) error { return between(s.Brightness, 0, 255) }},
	{"saturation",
		func(s *Settings, v string) error {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return fmt.Errorf("must be a number, got %q", v)
			}
			s.Saturation = f
			return nil
		},
		func(s *Settings) error {
			if s.Saturation == AutoSaturation || s.Saturation >= 0 && !math.IsInf(s.Saturation, 0) {
				return nil
			}
			return fmt.Errorf("must be 0 or more, got %g", s.Saturation)
		}},
	{"gradient",
		func(s *Settings, v string) error {
			switch strings.ToLower(v) {
			case "true", "1", "yes":
				s.Gradient = true
			case "false", "0", "no":
				s.Gradient = false
			default:
				return fmt.Errorf("must be true or false, got %q", v)
			}
			return nil
		},
		func(s *Settings) error { return nil }},
	{"gradient_leds",
		func(s *Settings, v string) error { return parseInt(&s.GradientLEDs, v) },
		func(s *Settings) error {
			if s.GradientLEDs < 0 {
				return fmt.Errorf("must be 0 or more, got %d", s.GradientLEDs)
			}
			return nil
		}},
	{"gradient_sample",
		func(s *Settings, v string) error { s.GradientSample = v; return nil },
		func(s *Settings) error {
			s.GradientSample = strings.ToLower(s.GradientSample)
			return oneOf(s.GradientSample, "average", "row")
		}},
	{"gradient_row",
		func(s *Settings, v string) error { return parseInt(&s.GradientRow, v) },
		func(s *Settings) error { return between(s.GradientRow, 0, 100) }},
}

// Normalize checks every setting and rewrites aliases such as "foreground".
func (s *Settings) Normalize() error {
	var errs []error
	for _, f := range fields {
		if err := f.check(s); err != nil {
			errs = append(errs, fmt.Errorf("%s %w", f.key, err))
		}
	}
	return errors.Join(errs...)
}

// Load reads path. A missing file gives the defaults.
// The settings are always usable: a key with a bad value keeps its default and is named in the error.
func Load(path string) (Settings, error) {
	s := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	values := parseFlat(string(data))
	var errs []error
	for _, f := range fields {
		v := values[f.key]
		if v == "" {
			continue
		}
		next := s
		err := f.parse(&next, v)
		if err == nil {
			err = f.check(&next)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %s %w", path, f.key, err))
			continue
		}
		s = next
	}
	return s, errors.Join(errs...)
}

// Save writes the settings to path. An automatic saturation is left out, so it stays automatic.
func (s Settings) Save(path string) error {
	if err := s.Normalize(); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ip = \"%s\"\nsource = \"%s\"\nbrightness = %d\n", s.IP, s.Source, s.Brightness)
	if s.Saturation != AutoSaturation {
		fmt.Fprintf(&b, "saturation = %g\n", s.Saturation)
	}
	fmt.Fprintf(&b, "gradient = %t\ngradient_leds = %d\ngradient_sample = \"%s\"\ngradient_row = %d\n",
		s.UseGradient(), s.GradientLEDs, s.GradientSample, s.GradientRow)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

var keyValueLine = regexp.MustCompile(`(?m)^(\w+)[ \t]*=[ \t]*(.+)$`)

// parseFlat reads key = value lines; there are no nested tables.
func parseFlat(text string) map[string]string {
	values := map[string]string{}
	for _, m := range keyValueLine.FindAllStringSubmatch(text, -1) {
		v := strings.TrimSpace(m[2])
		if quoted, ok := strings.CutPrefix(v, `"`); ok {
			v, _, _ = strings.Cut(quoted, `"`)
		} else {
			v, _, _ = strings.Cut(v, "#") // comment after the value
		}
		values[m[1]] = strings.TrimSpace(v)
	}
	return values
}

func parseInt(dst *int, v string) error {
	n, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("must be a whole number, got %q", v)
	}
	*dst = n
	return nil
}

func between(n, lo, hi int) error {
	if n < lo || n > hi {
		return fmt.Errorf("must be %d–%d, got %d", lo, hi, n)
	}
	return nil
}

func oneOf(v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("must be one of %s, got %q", strings.Join(allowed, ", "), v)
}
