package main

import (
	"slices"
	"testing"

	"github.com/ericdahl-dev/omarchy-wled/internal/config"
)

func formWith(change func(*config.Settings)) *tuiForm {
	s := config.Default()
	s.IP = "10.0.0.1"
	if change != nil {
		change(&s)
	}
	f := newTuiForm(s)
	return &f
}

func press(f *tuiForm, focus tuiFocus, keys ...string) formAction {
	f.focus = focus
	var last formAction
	for _, k := range keys {
		last = f.key(k)
	}
	return last
}

func TestForm_TabVisitsOnlyVisibleFields(t *testing.T) {
	f := formWith(nil)
	tour := func() []tuiFocus {
		f.focus = focusIP
		var seen []tuiFocus
		for {
			seen = append(seen, f.focus)
			if f.key("tab"); f.focus == focusIP {
				return seen
			}
		}
	}
	want := []tuiFocus{focusIP, focusSource, focusBrightness, focusSaturation, focusService, focusSave, focusQuit}
	if got := tour(); !slices.Equal(got, want) {
		t.Errorf("accent: %v", got)
	}
	press(f, focusSource, "right", "right")
	press(f, focusGradient, " ")
	press(f, focusGradientSample, " ")
	want = slices.Insert(want, 2, focusGradient, focusGradientSample, focusGradientRow)
	if got := tour(); !slices.Equal(got, want) {
		t.Errorf("wallpaper row gradient: %v", got)
	}
	if f.key("shift+tab"); f.focus != focusQuit {
		t.Errorf("shift+tab from the first field: %v", f.focus)
	}
}

func TestForm_KeysChangeSettings(t *testing.T) {
	bg := func(s *config.Settings) { s.Source, s.Gradient = "bg", true }
	for _, c := range []struct {
		name  string
		start func(*config.Settings)
		focus tuiFocus
		keys  []string
		want  func(*config.Settings)
	}{
		{"source wraps", nil, focusSource, []string{"left"}, func(s *config.Settings) { s.Source = "bg" }},
		{"brightness step", nil, focusBrightness, []string{"left"}, func(s *config.Settings) { s.Brightness = 250 }},
		{"brightness stops at 0", func(s *config.Settings) { s.Brightness = 5 }, focusBrightness, []string{"h", "h"}, func(s *config.Settings) { s.Brightness = 0 }},
		{"saturation from the source default", nil, focusSaturation, []string{"right"}, func(s *config.Settings) { s.Saturation = 1.22 }},
		{"gradient off", bg, focusGradient, []string{" "}, func(s *config.Settings) { s.Source = "bg" }},
		{"gradient row", bg, focusGradientRow, []string{"up", "up", "down"}, func(s *config.Settings) { bg(s); s.GradientRow = 51 }},
		{"leaving the wallpaper drops the gradient", bg, focusSource, []string{"right", "left"}, func(s *config.Settings) { s.Source = "bg" }},
	} {
		f, want := formWith(c.start), formWith(c.want).settings
		if a := press(f, c.focus, c.keys...); a != formChanged || f.settings != want {
			t.Errorf("%s: action %v\n got %+v\nwant %+v", c.name, a, f.settings, want)
		}
	}
}

func TestForm_UntouchedValuesStayExact(t *testing.T) {
	f := formWith(func(s *config.Settings) { s.Brightness, s.Saturation = 200, 2.55 })
	press(f, focusSource, "right")
	if f.settings.Brightness != 200 || f.settings.Saturation != 2.55 {
		t.Errorf("sliders that were not moved changed: %+v", f.settings)
	}
}

func TestForm_SaturationFollowsSourceUntilSliderMoves(t *testing.T) {
	f := formWith(nil)
	for i, want := range []int{120, 100, 100, 120} { // accent, fg, bg, accent
		if i > 0 {
			press(f, focusSource, "right")
		}
		if f.saturationPct() != want || f.settings.Saturation != config.AutoSaturation {
			t.Errorf("%s: slider %d, want %d", f.settings.Source, f.saturationPct(), want)
		}
	}
	press(f, focusSaturation, "right")
	press(f, focusSource, "right")
	if f.settings.Source != "fg" || f.settings.Saturation != 1.22 {
		t.Errorf("a chosen saturation should stay: %+v", f.settings)
	}
}

func TestForm_Actions(t *testing.T) {
	for _, c := range []struct {
		focus tuiFocus
		key   string
		want  formAction
	}{
		{focusIP, "q", formText}, {focusIP, "s", formText}, {focusIP, "left", formText},
		{focusBrightness, "q", formQuit}, {focusBrightness, "s", formSave}, {focusBrightness, " ", formNothing},
		{focusSource, "x", formNothing}, {focusSource, "tab", formMoved},
		{focusService, " ", formToggleService}, {focusService, "left", formNothing},
		{focusSave, "enter", formSave}, {focusSave, " ", formSave}, {focusSave, "right", formNothing},
		{focusQuit, "enter", formQuit}, {focusQuit, " ", formNothing},
	} {
		if got := press(formWith(nil), c.focus, c.key); got != c.want {
			t.Errorf("field %v key %q: got %v, want %v", c.focus, c.key, got, c.want)
		}
	}
}

func TestForm_CheckedNeedsAnIP(t *testing.T) {
	f := formWith(nil)
	f.setIP("  ")
	if _, err := f.checked(); err == nil {
		t.Error("want an error without an IP")
	}
	f.setIP(" wled.local ")
	if s, err := f.checked(); err != nil || s.IP != "wled.local" {
		t.Errorf("got %q, %v", s.IP, err)
	}
}
