package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ericdahl-dev/omarchy-wled/internal/config"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/wledtest"
)

// mainModel returns a TUI on a theme with a gray accent. No service runs unless systemctl says so.
func mainModel(t *testing.T, address string, systemctl systemctlRunner) *tuiModel {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	paths.Init()
	if err := os.MkdirAll(filepath.Dir(paths.ColorsToml), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ColorsToml, []byte("accent = \"#404040\"\nforeground = \"#808080\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if systemctl == nil {
		systemctl = func(string, ...string) int { return 1 }
	}
	testSystemctl = systemctl
	t.Cleanup(func() { testSystemctl = nil })
	cfg := config.Default()
	cfg.IP, cfg.Saturation = address, 1
	return newTuiModel(cfg, nil)
}

func send(m *tuiModel, msg tea.Msg) tea.Cmd {
	_, cmd := m.Update(msg)
	return cmd
}

func hit(m *tuiModel, focus tuiFocus, key tea.KeyType) tea.Cmd {
	m.form.focus = focus
	return send(m, tea.KeyMsg{Type: key})
}

// tick ends the wait before a preview and returns the push.
func tick(m *tuiModel) tea.Cmd { return send(m, previewTickMsg{scheduleID: m.previewScheduleID}) }

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestTUIPreview_SendsBrightnessAndAddressChanges(t *testing.T) {
	a, b := wledtest.Start(t, 0), wledtest.Start(t, 0)
	m := mainModel(t, a.Address, nil)
	send(m, tick(m)())
	hit(m, focusBrightness, tea.KeyLeft)
	send(m, tick(m)())
	if posts := a.Received(); len(posts) != 2 || posts[1].Brightness != 250 {
		t.Errorf("want a second POST with lower brightness, got %+v", posts)
	}
	m.form.setIP(b.Address)
	send(m, tick(m)())
	if n := len(b.Received()); n != 1 {
		t.Errorf("new address got %d POSTs, want 1", n)
	}
}

func TestTUIPreview_SwatchFollowsTheFormWhenWLEDFails(t *testing.T) {
	srv := wledtest.Start(t, 0, 200, 500)
	m := mainModel(t, srv.Address, nil)
	send(m, tick(m)())
	if m.previewRGB != [3]uint8{64, 64, 64} || m.previewErr != "" {
		t.Fatalf("first preview: %v %q", m.previewRGB, m.previewErr)
	}
	hit(m, focusSource, tea.KeyRight)
	send(m, tick(m)())
	if m.previewRGB != [3]uint8{128, 128, 128} || m.previewErr == "" {
		t.Errorf("want the new color and an error, got %v %q", m.previewRGB, m.previewErr)
	}
}

func TestTUI_KeysWorkWhileWLEDHangs(t *testing.T) {
	arrived, release := make(chan struct{}, 9), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		<-release
	}))
	defer srv.Close()
	m := mainModel(t, strings.TrimPrefix(srv.URL, "http://"), nil)

	push := tick(m)
	done := make(chan tea.Msg)
	go func() { done <- push() }()
	<-arrived // the device has the request and does not answer
	for range 3 {
		hit(m, focusBrightness, tea.KeyLeft)
		if tick(m) != nil {
			t.Fatal("a second push must wait for the first")
		}
	}
	if !strings.Contains(m.View(), "Brightness: 94%") {
		t.Error("the screen should show the new brightness")
	}
	close(release)
	again := send(m, <-done)
	if again == nil {
		t.Fatal("the change made in the meantime should be pushed")
	}
	if send(m, again()) != nil || m.previewErr != "" {
		t.Errorf("want one push for all changes and no error, got %q", m.previewErr)
	}
}

func TestTUI_SaveDuringSaveKeepsTheLastSettings(t *testing.T) {
	m := mainModel(t, "10.0.0.1", nil)
	first := hit(m, focusSave, tea.KeyEnter)
	hit(m, focusBrightness, tea.KeyLeft)
	if hit(m, focusSave, tea.KeyEnter) != nil {
		t.Fatal("the second save must wait")
	}
	if hit(m, focusQuit, tea.KeyEnter) != nil {
		t.Fatal("quit must wait for the saves")
	}
	second := send(m, first())
	if got, _ := config.Load(paths.ConfigPath); got.Brightness != 255 {
		t.Fatalf("first save: %+v", got)
	}
	if !isQuit(send(m, second())) {
		t.Error("should quit after the last save")
	}
	if got, _ := config.Load(paths.ConfigPath); got.Brightness != 250 {
		t.Errorf("second save was lost: %+v", got)
	}
}

func TestTUI_FailedSaveCancelsQuit(t *testing.T) {
	m := mainModel(t, "10.0.0.1", nil)
	if err := os.WriteFile(filepath.Dir(paths.ConfigPath), nil, 0o644); err != nil { // a file where the folder should be
		t.Fatal(err)
	}
	save := hit(m, focusSave, tea.KeyEnter)
	send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if send(m, save()) != nil || !m.toastErr {
		t.Errorf("should stay and show the error, got %q", m.toast)
	}
	if !isQuit(send(m, tea.KeyMsg{Type: tea.KeyEsc})) {
		t.Error("the next esc should quit")
	}
}

func TestTUI_ServiceStartsAndStops(t *testing.T) {
	var calls []string
	m := mainModel(t, "10.0.0.1", func(_ string, arg ...string) int {
		calls = append(calls, strings.Join(arg, " "))
		return 0
	})
	for _, on := range []bool{true, false} {
		calls = nil
		toggle := hit(m, focusService, tea.KeySpace)
		if len(calls) != 0 {
			t.Fatalf("systemctl ran inside Update: %v", calls)
		}
		if hit(m, focusService, tea.KeySpace) != nil {
			t.Error("a second toggle must be ignored while the first runs")
		}
		send(m, toggle())
		want := map[bool]string{true: "--user enable --now omarchy-wled", false: "--user disable --now omarchy-wled"}[on]
		if m.serviceOn != on || m.toastErr || len(calls) == 0 || calls[len(calls)-1] != want {
			t.Errorf("on=%v: serviceOn %v, toast %q, calls %v", on, m.serviceOn, m.toast, calls)
		}
	}
}

func TestTUI_BadValueIsShownAndReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("ip = \"10.0.0.1\"\nsource = \"bg\"\ngradient_leds = -1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTuiModel(config.Load(path))
	if m.screen != tuiScreenMain || !m.toastErr || m.form.settings.Source != "bg" {
		t.Errorf("want the form with an error, got screen %v, toast %q", m.screen, m.toast)
	}
	if cfg, err := m.form.checked(); err != nil || cfg.GradientLEDs != 0 {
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
	send(m, send(m, tea.KeyMsg{Type: tea.KeyEnter})())
	got, err := config.Load(paths.ConfigPath)
	cfg.IP = "10.0.0.9"
	if err != nil || got != cfg || m.screen != tuiScreenMain {
		t.Errorf("got %+v, %v, want %+v", got, err, cfg)
	}
}
