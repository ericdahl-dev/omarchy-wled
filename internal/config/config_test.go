package config

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadText(t *testing.T, text string) (Settings, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoad_MissingFileGivesValidDefaults(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil || s != Default() {
		t.Errorf("got %+v, %v", s, err)
	}
	if err := s.Normalize(); err != nil {
		t.Errorf("defaults must be valid: %v", err)
	}
}

func TestSaveThenLoad(t *testing.T) {
	auto := Default()
	auto.IP = "10.0.0.1"
	for _, want := range []Settings{
		auto,
		{IP: "10.0.0.2", Source: "bg", Brightness: 0, Saturation: 0, Gradient: true, GradientLEDs: 120, GradientSample: "row", GradientRow: 17},
	} {
		path := filepath.Join(t.TempDir(), "new", "config.toml")
		if err := want.Save(path); err != nil {
			t.Fatal(err)
		}
		if got, err := Load(path); err != nil || got != want {
			t.Errorf("got %+v, %v, want %+v", got, err, want)
		}
	}
	bad := auto
	bad.Brightness = 300
	if err := bad.Save(filepath.Join(t.TempDir(), "c.toml")); err == nil {
		t.Error("invalid settings should not be saved")
	}
}

func TestSaturationDefaultDependsOnSource(t *testing.T) {
	for source, want := range map[string]float64{"accent": 1.2, "fg": 1, "foreground": 1, "bg": 1} {
		s, err := loadText(t, "source = \""+source+"\"\n")
		if err != nil || s.EffectiveSaturation() != want {
			t.Errorf("%s: got %v, %v, want %v", source, s.EffectiveSaturation(), err, want)
		}
	}
	if s, err := loadText(t, "saturation = 0"); err != nil || s.EffectiveSaturation() != 0 {
		t.Errorf("0 is a real value: got %+v, %v", s, err)
	}
}

func TestLoad_BadValueKeepsDefaultAndIsNamed(t *testing.T) {
	for _, line := range []string{
		`source = "Bogus"`, `brightness = 256`, `brightness = "high"`, `saturation = -0.5`, `saturation = NaN`,
		`gradient = maybe`, `gradient_leds = -1`, `gradient_sample = "x"`, `gradient_row = 150`,
	} {
		s, err := loadText(t, "ip = \"10.0.0.1\"\n"+line+"\n")
		key, _, _ := strings.Cut(line, " ")
		if err == nil || !strings.Contains(err.Error(), key+" must be") {
			t.Errorf("%s: error %v", line, err)
		}
		want := Default()
		want.IP = "10.0.0.1"
		if s != want {
			t.Errorf("%s: got %+v", line, s)
		}
	}
}

func TestLoad_CommentsAliasesAndEmptyValues(t *testing.T) {
	s, err := loadText(t, "ip = \"10.0.0.1\" # desk\nsource =\nbrightness = 128 # dim\ngradient_sample = \"ROW\"\ngradient = yes\r\n")
	want := Default()
	want.IP, want.Brightness, want.GradientSample, want.Gradient = "10.0.0.1", 128, "row", true
	if err != nil || s != want {
		t.Errorf("got %+v, %v", s, err)
	}
	if s.UseGradient() {
		t.Error("gradient should have no effect without source bg")
	}
}

func TestNormalize_NamesEveryProblem(t *testing.T) {
	s := Default()
	s.Brightness, s.Saturation = -1, math.Inf(1)
	err := s.Normalize()
	if err == nil || !strings.Contains(err.Error(), "brightness") || !strings.Contains(err.Error(), "saturation") {
		t.Errorf("got %v", err)
	}
}
