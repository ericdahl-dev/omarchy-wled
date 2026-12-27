package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseArgs_FlagsWorkOnEitherSideOfIP(t *testing.T) {
	for _, line := range []string{
		"192.168.1.50 -source bg -brightness 200 -gradient -once",
		"-source bg -brightness 200 -gradient -once 192.168.1.50",
		"-source bg -brightness 200 192.168.1.50 -gradient -once",
	} {
		opts, err := parseArgs(strings.Fields(line), map[string]string{"ip": "10.0.0.1"}, &bytes.Buffer{})
		if err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		if opts.wledIP != "192.168.1.50" || opts.sourceName != "bg" || opts.brightness != 200 || !opts.bgGradient || !opts.once {
			t.Errorf("%s: got %+v", line, *opts)
		}
	}
}

func TestParseArgs_RejectsSecondPositional(t *testing.T) {
	var out bytes.Buffer
	_, err := parseArgs([]string{"192.168.1.50", "-once", "extra"}, map[string]string{}, &out)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), `"extra"`) {
		t.Errorf("message should name the argument, got %q", out.String())
	}
}
