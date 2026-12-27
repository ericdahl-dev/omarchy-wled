package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ericdahl-dev/omarchy-wled/internal/config"
)

func TestParseArgs_FlagsWorkOnEitherSideOfIP(t *testing.T) {
	saved := config.Default()
	saved.IP = "10.0.0.1"
	for _, line := range []string{
		"192.168.1.50 -source bg -brightness 200 -gradient -once",
		"-source bg -brightness 200 -gradient -once 192.168.1.50",
		"-source bg -brightness 200 192.168.1.50 -gradient -once",
	} {
		opts, err := parseArgs(strings.Fields(line), saved, &bytes.Buffer{})
		if err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		set := opts.settings
		if set.IP != "192.168.1.50" || set.Source != "bg" || set.Brightness != 200 || !set.Gradient || !opts.once {
			t.Errorf("%s: got %+v", line, *opts)
		}
	}
}

func TestParseArgs_RejectsSecondPositional(t *testing.T) {
	var out bytes.Buffer
	_, err := parseArgs([]string{"192.168.1.50", "-once", "extra"}, config.Default(), &out)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), `"extra"`) {
		t.Errorf("message should name the argument, got %q", out.String())
	}
}

func TestCLI_SavedAndRequestedSettings(t *testing.T) {
	saved := config.Default()
	saved.IP, saved.Source, saved.Gradient = "10.0.0.1", "bg", true
	for _, tc := range []struct {
		args       string
		wantErr    string
		saturation float64
		gradient   bool
	}{
		{args: "", saturation: 1.0, gradient: true},
		{args: "-source accent", saturation: 1.2}, // the saved gradient does not apply
		{args: "-source foreground", saturation: 1.0},
		{args: "-source accent -saturation 0.5", saturation: 0.5},
		{args: "-source accent -gradient", wantErr: "-gradient requires -source bg"},
		{args: "-source Bogus", wantErr: "source must be one of"},
		{args: "-brightness 300", wantErr: "brightness must be 0–255"},
		{args: "-gradient-leds -1", wantErr: "gradient_leds must be 0 or more"},
		{args: "-gradient-sample x", wantErr: "gradient_sample must be one of"},
		{args: "-gradient-row 101", wantErr: "gradient_row must be 0–100"},
	} {
		opts, err := parseArgs(strings.Fields(tc.args), saved, &bytes.Buffer{})
		if err != nil {
			t.Errorf("%q: %v", tc.args, err)
			continue
		}
		err = opts.validate()
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%q: got error %v, want %q", tc.args, err, tc.wantErr)
			}
			continue
		}
		got := pushSettings(opts.settings)
		if err != nil || got.Saturation != tc.saturation || got.Gradient != tc.gradient {
			t.Errorf("%q: got %+v, %v", tc.args, got, err)
		}
	}
}
