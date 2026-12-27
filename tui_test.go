package main

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ericdahl-dev/omarchy-wled/internal/config"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/wledtest"
)

// previewModel returns a TUI on a theme with a gray accent, showing its first preview.
func previewModel(t *testing.T, address string) *tuiModel {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	paths.Init()
	if err := os.MkdirAll(filepath.Dir(paths.ColorsToml), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ColorsToml, []byte("accent = \"#404040\"\nforeground = \"#808080\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.IP, cfg.Saturation = address, 1
	m := newTuiModel(cfg, nil)
	m.runPreview()
	return m
}

func pressRight(m *tuiModel, focus tuiFocus) {
	m.focus = focus
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m.Update(previewTickMsg{scheduleID: m.previewScheduleID})
}

func TestTUIPreview_SendsBrightnessAndAddressChanges(t *testing.T) {
	a, b := wledtest.Start(t, 0), wledtest.Start(t, 0)
	m := previewModel(t, a.Address)
	m.focus = focusBrightness
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m.Update(previewTickMsg{scheduleID: m.previewScheduleID})
	if posts := a.Received(); len(posts) != 2 || posts[1].Brightness >= 255 {
		t.Errorf("want a second POST with lower brightness, got %+v", posts)
	}
	m.mainTI.SetValue(b.Address)
	m.runPreview()
	if n := len(b.Received()); n != 1 {
		t.Errorf("new address got %d POSTs, want 1", n)
	}
}

func TestTUIPreview_SwatchFollowsTheFormWhenWLEDFails(t *testing.T) {
	srv := wledtest.Start(t, 0, 200, 500)
	m := previewModel(t, srv.Address)
	if m.previewRGB != [3]uint8{64, 64, 64} || m.previewErr != "" {
		t.Fatalf("first preview: %v %q", m.previewRGB, m.previewErr)
	}
	pressRight(m, focusSource)
	if m.previewRGB != [3]uint8{128, 128, 128} || m.previewErr == "" {
		t.Errorf("want the new color and an error, got %v %q", m.previewRGB, m.previewErr)
	}
}

func TestTUI_SaturationFollowsSourceUntilSliderMoves(t *testing.T) {
	cfg := config.Default()
	cfg.IP = "10.0.0.1"
	m := newTuiModel(cfg, nil)
	for i, want := range []float64{1.2, 1.0, 1.0, 1.2} { // accent, fg, bg, accent
		if i > 0 {
			m.focus = focusSource
			m.Update(tea.KeyMsg{Type: tea.KeyRight})
		}
		got := m.currentConfigFromForm()
		if got.EffectiveSaturation() != want || m.satPct != int(want*100) || got.Saturation != config.AutoSaturation {
			t.Errorf("%s: saturation %v, slider %d, want %v", got.Source, got.Saturation, m.satPct, want)
		}
	}
	m.focus = focusSaturation
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m.focus = focusSource
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if got := m.currentConfigFromForm(); got.Source != "fg" || got.Saturation != 1.22 {
		t.Errorf("a chosen saturation should stay: %+v", got)
	}
}

func TestTUI_BadValueIsShownAndReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("ip = \"10.0.0.1\"\nsource = \"bg\"\ngradient_leds = -1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTuiModel(config.Load(path))
	if m.screen != tuiScreenMain || !m.toastErr || m.sourceIx != sourceIndexWallpaper {
		t.Errorf("want the form with an error, got screen %v, toast %q", m.screen, m.toast)
	}
	cfg := m.currentConfigFromForm()
	if err := checkForm(&cfg); err != nil || cfg.GradientLEDs != 0 {
		t.Errorf("form should be savable: %+v, %v", cfg, err)
	}
}

func TestTUI_SetupKeepsOtherSavedSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	paths.Init()
	cfg := config.Default()
	cfg.Source, cfg.Brightness = "bg", 51
	m := newTuiModel(cfg, nil)
	if m.screen != tuiScreenSetup {
		t.Fatal("no IP should show setup")
	}
	m.setupTI.SetValue("10.0.0.9")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got, err := config.Load(paths.ConfigPath)
	cfg.IP = "10.0.0.9"
	if err != nil || got != cfg || m.screen != tuiScreenMain {
		t.Errorf("got %+v, %v, want %+v", got, err, cfg)
	}
}
