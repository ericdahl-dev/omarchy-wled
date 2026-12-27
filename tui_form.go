package main

import (
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/ericdahl-dev/omarchy-wled/internal/config"
)

// tuiForm turns keys into settings. It knows nothing about the screen, WLED or systemd.
type tuiForm struct {
	settings config.Settings // a value stays exactly as saved until its field is changed
	focus    tuiFocus
}

type tuiFocus int

const (
	focusIP tuiFocus = iota
	focusSource
	focusGradient // wallpaper spatial strip (only when source = Wallpaper)
	focusGradientSample
	focusGradientRow
	focusBrightness
	focusSaturation
	focusService
	focusSave
	focusQuit
)

// formAction is what the screen has to do after a key.
type formAction int

const (
	formNothing formAction = iota
	formMoved              // the focus changed
	formText               // the key belongs to the IP text field
	formChanged            // a setting changed
	formSave
	formToggleService
	formQuit
)

var tuiSources = []struct{ name, label string }{
	{"accent", "Accent"},
	{"fg", "Foreground"},
	{"bg", "Wallpaper avg"},
}

func newTuiForm(saved config.Settings) tuiForm {
	saved.Gradient = saved.UseGradient()
	return tuiForm{settings: saved}
}

// key applies one key, named as in tea.KeyMsg.String().
func (f *tuiForm) key(k string) formAction {
	switch k {
	case "tab":
		f.moveFocus(1)
		return formMoved
	case "shift+tab":
		f.moveFocus(-1)
		return formMoved
	}
	if f.focus == focusIP {
		return formText
	}
	switch k {
	case "q":
		return formQuit
	case "s":
		return formSave
	}

	step := 0
	switch k {
	case "left", "down", "h":
		step = -1
	case "right", "up", "l":
		step = 1
	}
	press := k == " " || k == "enter"
	s := &f.settings
	switch {
	case f.focus == focusService && k == " ":
		return formToggleService
	case f.focus == focusSave && press:
		return formSave
	case f.focus == focusQuit && k == "enter":
		return formQuit
	case f.focus == focusGradient && k == " ":
		s.Gradient = !s.Gradient
	case f.focus == focusGradientSample && (step != 0 || k == " "):
		if s.GradientSample == "row" {
			s.GradientSample = "average"
		} else {
			s.GradientSample = "row"
		}
	case step == 0:
		return formNothing
	case f.focus == focusSource:
		s.Source = tuiSources[(f.sourceIndex()+step+len(tuiSources))%len(tuiSources)].name
		s.Gradient = s.UseGradient()
	case f.focus == focusGradientRow:
		s.GradientRow = max(0, min(100, s.GradientRow+step))
	case f.focus == focusBrightness:
		s.Brightness = brightnessPctTo255(clampEven(f.brightnessPct()+2*step, 0, 100))
	case f.focus == focusSaturation:
		s.Saturation = float64(clampEven(f.saturationPct()+2*step, 0, 200)) / 100
	default:
		return formNothing
	}
	return formChanged
}

func (f *tuiForm) setIP(text string) { f.settings.IP = strings.TrimSpace(text) }

// checked returns the settings, ready to push or save.
func (f *tuiForm) checked() (config.Settings, error) {
	s := f.settings
	if s.IP == "" {
		return s, errors.New("ip must not be empty")
	}
	err := s.Normalize()
	return s, err
}

func (f *tuiForm) sourceIndex() int {
	for i, src := range tuiSources {
		if src.name == f.settings.Source {
			return i
		}
	}
	return 0
}

// brightnessPct is the slider position, 0–100 in steps of 2.
func (f *tuiForm) brightnessPct() int {
	return clampEven(brightness255ToPct(f.settings.Brightness), 0, 100)
}

// saturationPct is the slider position, 0–200 in steps of 2. It follows the source until it is moved.
func (f *tuiForm) saturationPct() int {
	return clampEven(int(math.Round(min(f.settings.EffectiveSaturation(), 2)*100)), 0, 200)
}

// fields lists what is on the screen now, in tab order.
func (f *tuiForm) fields() []tuiFocus {
	seq := []tuiFocus{focusIP, focusSource}
	if f.settings.Source == "bg" {
		seq = append(seq, focusGradient)
		if f.settings.Gradient {
			seq = append(seq, focusGradientSample)
			if f.settings.GradientSample == "row" {
				seq = append(seq, focusGradientRow)
			}
		}
	}
	return append(seq, focusBrightness, focusSaturation, focusService, focusSave, focusQuit)
}

func (f *tuiForm) shows(field tuiFocus) bool { return slices.Contains(f.fields(), field) }

func (f *tuiForm) moveFocus(dir int) {
	seq := f.fields()
	f.focus = seq[(slices.Index(seq, f.focus)+dir+len(seq))%len(seq)]
}

func clampEven(v, lo, hi int) int {
	v = max(lo, min(hi, v))
	return v - v%2
}
