package main

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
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
	m := newTuiModel(&tuiConfig{IP: address, Source: "accent", Brightness: 255, Saturation: 1})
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
