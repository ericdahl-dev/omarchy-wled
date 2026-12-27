package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/ericdahl-dev/omarchy-wled/internal/config"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/push"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"golang.org/x/term"
)

// tuiStdin is used for TTY checks and the Bubble Tea program (override in tests).
var tuiStdin = os.Stdin

// runTUI starts the configuration TUI (omarchy-wled tui subcommand).
func runTUI() error {
	paths.Init()
	if !term.IsTerminal(int(tuiStdin.Fd())) {
		return fmt.Errorf("omarchy-wled tui requires a terminal (stdin is not a TTY)")
	}
	m := newTuiModel(config.Load(paths.ConfigPath))
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithInput(tuiStdin))
	_, err := p.Run()
	return err
}

// ---------------------------------------------------------------------------
// Bubble Tea model
// ---------------------------------------------------------------------------

type tuiScreen int

const (
	tuiScreenSetup tuiScreen = iota
	tuiScreenMain
)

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

const (
	sourceIndexAccent     = 0
	sourceIndexForeground = 1
	sourceIndexWallpaper  = 2
	sourceMaxIdx          = sourceIndexWallpaper
)

var sourceLabels = []string{"Accent", "Foreground", "Wallpaper avg"}

func sourceIdxFromName(name string) int {
	switch name {
	case "fg":
		return 1
	case "bg":
		return 2
	default:
		return 0
	}
}

func sourceIdxToName(idx int) string {
	switch idx {
	case 1:
		return "fg"
	case 2:
		return "bg"
	default:
		return "accent"
	}
}

type previewTickMsg struct{ scheduleID int }

type serviceActiveMsg struct{ active bool }

type tuiModel struct {
	screen    tuiScreen
	width     int
	setupTI   textinput.Model
	mainTI    textinput.Model
	focus     tuiFocus
	sourceIx  int
	brightPct int  // 0–100 step 2
	satPct    int  // 0–200 step 2 → saturation = satPct/100
	satAuto   bool // saturation follows the default of the source until the slider moves

	cfg                 config.Settings
	serviceOn           bool
	gradientOn          bool // wallpaper-only; persisted as cfg.Gradient when source is bg
	gradientSampleIsRow bool // false = average (full-height column), true = single scanline
	gradientRowPct      int  // 0–100 when gradientSampleIsRow

	pusher            push.Pusher
	previewRGB        [3]uint8
	previewRGBEnd     [3]uint8
	previewIsGradient bool

	previewErr string // WLED / read errors (cleared on successful preview)
	toast      string // save / service messages
	toastErr   bool

	// previewScheduleID increments on each schedulePreview; the tick message carries a copy.
	// A tick is stale if its ID does not match (a newer preview was scheduled).
	previewScheduleID int

	errSetup string
}

// newTuiModel starts from the saved settings; loadErr is shown, not fatal, so the user can fix it here.
func newTuiModel(saved config.Settings, loadErr error) *tuiModel {
	m := &tuiModel{width: 80}
	if loadErr != nil {
		m.errSetup = loadErr.Error()
		m.setToast(loadErr.Error(), true)
	}
	if saved.IP == "" {
		m.cfg = saved
		m.screen = tuiScreenSetup
		m.setupTI = textinput.New()
		m.setupTI.Placeholder = "e.g. 192.168.1.50"
		m.setupTI.CharLimit = 255
		m.setupTI.Focus()
		return m
	}
	m.showMain(saved)
	return m
}

// showMain fills the form from cfg and shows it.
func (m *tuiModel) showMain(cfg config.Settings) {
	m.cfg = cfg
	m.screen = tuiScreenMain
	m.focus = focusIP
	m.mainTI = textinput.New()
	m.mainTI.SetValue(cfg.IP)
	m.mainTI.CharLimit = 255
	m.mainTI.Focus()
	m.sourceIx = sourceIdxFromName(cfg.Source)
	m.brightPct = clampEven(brightness255ToPct(cfg.Brightness), 0, 100)
	m.satAuto = cfg.Saturation == config.AutoSaturation
	m.satPct = saturationToPct(cfg.EffectiveSaturation())
	m.gradientOn = cfg.UseGradient()
	m.gradientSampleIsRow = cfg.GradientSample == "row"
	m.gradientRowPct = cfg.GradientRow
}

func saturationToPct(saturation float64) int {
	return clampEven(int(math.Round(min(saturation, 2)*100)), 0, 200)
}

// setSource selects a source and applies what depends on it.
func (m *tuiModel) setSource(ix int) {
	m.sourceIx = ix
	if ix != sourceIndexWallpaper {
		m.gradientOn = false
	}
	if m.satAuto {
		m.satPct = saturationToPct(m.currentConfigFromForm().EffectiveSaturation())
	}
	m.ensureValidFocus()
}

func clampEven(v, lo, hi int) int {
	if v < lo {
		v = lo
	}
	if v > hi {
		v = hi
	}
	if v%2 != 0 {
		v--
	}
	return v
}

func (m *tuiModel) Init() tea.Cmd {
	if m.screen == tuiScreenSetup {
		return m.setupTI.Focus()
	}
	return tea.Batch(
		textinput.Blink,
		func() tea.Msg {
			sc := newServiceController(m.cfg.IP)
			return serviceActiveMsg{active: sc.IsActive()}
		},
		m.schedulePreview(),
	)
}

func (m *tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil

	case tea.KeyMsg:
		k := msg.String()
		if k == "ctrl+c" || k == "esc" {
			return m, tea.Quit
		}

		switch m.screen {
		case tuiScreenSetup:
			return m.updateSetupKey(msg)
		case tuiScreenMain:
			return m.updateMainKey(msg)
		}

	case serviceActiveMsg:
		m.serviceOn = msg.active
		return m, nil

	case previewTickMsg:
		if msg.scheduleID != m.previewScheduleID {
			return m, nil
		}
		return m.runPreview()
	}

	var cmd tea.Cmd
	if m.screen == tuiScreenSetup {
		m.setupTI, cmd = m.setupTI.Update(msg)
		return m, cmd
	}
	if m.focus == focusIP {
		m.mainTI, cmd = m.mainTI.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *tuiModel) updateSetupKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		ip := strings.TrimSpace(m.setupTI.Value())
		if ip == "" {
			m.errSetup = "IP address is required."
			return m, nil
		}
		m.errSetup = ""
		cfg := m.cfg
		cfg.IP = ip
		if err := cfg.Save(paths.ConfigPath); err != nil {
			m.errSetup = err.Error()
			return m, nil
		}
		m.showMain(cfg)
		return m, tea.Batch(
			textinput.Blink,
			func() tea.Msg {
				sc := newServiceController(m.cfg.IP)
				return serviceActiveMsg{active: sc.IsActive()}
			},
			m.schedulePreview(),
		)
	}
	var cmd tea.Cmd
	m.setupTI, cmd = m.setupTI.Update(msg)
	return m, cmd
}

func (m *tuiModel) updateMainKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	if k == "q" && m.focus != focusIP {
		return m, tea.Quit
	}
	if k == "s" && m.focus != focusIP {
		return m.doSave()
	}

	switch k {
	case "tab":
		m.cycleFocus(1)
		return m, m.syncFocus()
	case "shift+tab":
		m.cycleFocus(-1)
		return m, m.syncFocus()
	}

	if m.focus == focusIP {
		var cmd tea.Cmd
		m.mainTI, cmd = m.mainTI.Update(msg)
		cmd = tea.Batch(cmd, m.schedulePreview())
		return m, cmd
	}

	switch m.focus {
	case focusSource:
		switch k {
		case "left", "h":
			m.setSource((m.sourceIx + sourceMaxIdx) % (sourceMaxIdx + 1))
			return m, m.schedulePreview()
		case "right", "l":
			m.setSource((m.sourceIx + 1) % (sourceMaxIdx + 1))
			return m, m.schedulePreview()
		}
	case focusGradient:
		if k == " " {
			m.gradientOn = !m.gradientOn
			if !m.gradientOn && (m.focus == focusGradientSample || m.focus == focusGradientRow) {
				m.focus = focusGradient
			}
			return m, m.schedulePreview()
		}
	case focusGradientSample:
		switch k {
		case " ", "left", "right", "h", "l":
			m.gradientSampleIsRow = !m.gradientSampleIsRow
			if !m.gradientSampleIsRow && m.focus == focusGradientRow {
				m.focus = focusGradientSample
			}
			return m, m.schedulePreview()
		}
	case focusGradientRow:
		switch k {
		case "left", "down", "h":
			if m.gradientRowPct > 0 {
				m.gradientRowPct--
			}
			return m, m.schedulePreview()
		case "right", "up", "l":
			if m.gradientRowPct < 100 {
				m.gradientRowPct++
			}
			return m, m.schedulePreview()
		}
	case focusBrightness:
		switch k {
		case "left", "down", "h":
			m.brightPct = clampEven(m.brightPct-2, 0, 100)
			return m, m.schedulePreview()
		case "right", "up", "l":
			m.brightPct = clampEven(m.brightPct+2, 0, 100)
			return m, m.schedulePreview()
		}
	case focusSaturation:
		switch k {
		case "left", "down", "h":
			m.satPct = clampEven(m.satPct-2, 0, 200)
			m.satAuto = false
			return m, m.schedulePreview()
		case "right", "up", "l":
			m.satPct = clampEven(m.satPct+2, 0, 200)
			m.satAuto = false
			return m, m.schedulePreview()
		}
	case focusService:
		if k == " " {
			return m.toggleService()
		}
	case focusSave:
		if k == "enter" {
			return m.doSave()
		}
	case focusQuit:
		if k == "enter" {
			return m, tea.Quit
		}
	}

	// space on save = save
	if m.focus == focusSave && k == " " {
		return m.doSave()
	}
	return m, nil
}

func (m *tuiModel) syncFocus() tea.Cmd {
	if m.focus == focusIP {
		return m.mainTI.Focus()
	}
	m.mainTI.Blur()
	return nil
}

func (m *tuiModel) focusSequence() []tuiFocus {
	seq := []tuiFocus{focusIP, focusSource}
	if m.sourceIx == sourceIndexWallpaper {
		seq = append(seq, focusGradient)
		if m.gradientOn {
			seq = append(seq, focusGradientSample)
			if m.gradientSampleIsRow {
				seq = append(seq, focusGradientRow)
			}
		}
	}
	seq = append(seq, focusBrightness, focusSaturation, focusService, focusSave, focusQuit)
	return seq
}

func (m *tuiModel) cycleFocus(dir int) {
	seq := m.focusSequence()
	idx := 0
	for i, f := range seq {
		if f == m.focus {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(seq)) % len(seq)
	m.focus = seq[idx]
}

func (m *tuiModel) ensureValidFocus() {
	if m.focus == focusGradient && m.sourceIx != sourceIndexWallpaper {
		m.focus = focusSource
	}
	if m.focus == focusGradientSample || m.focus == focusGradientRow {
		if m.sourceIx != sourceIndexWallpaper || !m.gradientOn {
			m.focus = focusGradient
		}
	}
	if m.focus == focusGradientRow && !m.gradientSampleIsRow {
		m.focus = focusGradientSample
	}
}

// currentConfigFromForm returns the saved settings with the form's values on top.
func (m *tuiModel) currentConfigFromForm() config.Settings {
	cfg := m.cfg
	cfg.IP = strings.TrimSpace(m.mainTI.Value())
	cfg.Source = sourceIdxToName(m.sourceIx)
	cfg.Brightness = brightnessPctTo255(m.brightPct)
	cfg.Saturation = float64(m.satPct) / 100
	if m.satAuto {
		cfg.Saturation = config.AutoSaturation
	}
	cfg.Gradient = m.gradientOn
	cfg.GradientSample = "average"
	if m.gradientSampleIsRow {
		cfg.GradientSample = "row"
	}
	cfg.GradientRow = m.gradientRowPct
	return cfg
}

func (m *tuiModel) schedulePreview() tea.Cmd {
	m.previewScheduleID++
	id := m.previewScheduleID
	return tea.Tick(80*time.Millisecond, func(t time.Time) tea.Msg {
		return previewTickMsg{scheduleID: id}
	})
}

func (m *tuiModel) runPreview() (tea.Model, tea.Cmd) {
	cfg := m.currentConfigFromForm()
	if err := checkForm(&cfg); err != nil {
		m.previewErr = err.Error()
		return m, nil
	}
	res, err := m.pusher.Push(source.FromFlag(cfg.Source), pushSettings(cfg))
	m.previewErr = ""
	if err != nil {
		m.previewErr = err.Error()
	}
	// The colors are known even when WLED could not be reached.
	if n := len(res.Colors); n > 0 {
		m.previewRGB, m.previewRGBEnd = res.Colors[0], res.Colors[n-1]
		m.previewIsGradient = res.Gradient
	}
	return m, nil
}

func (m *tuiModel) setToast(msg string, isErr bool) {
	m.toast = msg
	m.toastErr = isErr
}

func checkForm(cfg *config.Settings) error {
	if cfg.IP == "" {
		return errors.New("ip must not be empty")
	}
	return cfg.Normalize()
}

func (m *tuiModel) doSave() (tea.Model, tea.Cmd) {
	cfg := m.currentConfigFromForm()
	if err := checkForm(&cfg); err != nil {
		m.setToast(err.Error(), true)
		return m, nil
	}
	was := newServiceController(cfg.IP).IsActive()
	if err := cfg.Save(paths.ConfigPath); err != nil {
		m.setToast(err.Error(), true)
		return m, nil
	}
	m.cfg = cfg
	m.previewErr = ""
	if was {
		if err := newServiceController(cfg.IP).Restart(); err != nil {
			m.setToast(fmt.Sprintf("Saved (service restart failed: %v)", err), true)
			return m, nil
		}
		m.setToast("Saved and service restarted.", false)
	} else {
		m.setToast("Configuration saved.", false)
	}
	return m, m.schedulePreview()
}

func (m *tuiModel) toggleService() (tea.Model, tea.Cmd) {
	cfg := m.currentConfigFromForm()
	if err := checkForm(&cfg); err != nil {
		m.setToast(err.Error(), true)
		return m, nil
	}
	if err := cfg.Save(paths.ConfigPath); err != nil {
		m.setToast(err.Error(), true)
		return m, nil
	}
	m.cfg = cfg
	m.previewErr = ""
	sc := newServiceController(cfg.IP)
	if m.serviceOn {
		if err := sc.Disable(); err != nil {
			m.setToast(fmt.Sprintf("Service error: %v", err), true)
			return m, nil
		}
		m.serviceOn = false
		m.setToast(fmt.Sprintf("Service stopped and disabled: %s", cfg.IP), false)
		return m, nil
	}
	if err := sc.Enable(); err != nil {
		m.setToast(fmt.Sprintf("Service error: %v", err), true)
		return m, nil
	}
	m.serviceOn = true
	m.setToast(fmt.Sprintf("Settings saved — service started: omarchy-wled → %s", cfg.IP), false)
	return m, nil
}

func (m *tuiModel) View() string {
	if m.width <= 0 {
		m.width = 80
	}
	accent := lipgloss.Color("#82FB9C")
	errColor := lipgloss.Color("#FF6B6B")
	okColor := accent
	title := lipgloss.NewStyle().Foreground(accent).Bold(true).Width(m.width).Align(lipgloss.Center)
	normal := lipgloss.NewStyle().Width(m.width - 4)
	small := lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")).Width(m.width - 4)

	if m.screen == tuiScreenSetup {
		var b strings.Builder
		b.WriteString(title.Render("omarchy-wled") + "\n\n")
		b.WriteString(normal.Render("Welcome — enter your WLED IP or hostname.") + "\n\n")
		b.WriteString(m.setupTI.View() + "\n")
		if m.errSetup != "" {
			b.WriteString(lipgloss.NewStyle().Foreground(errColor).Render(m.errSetup) + "\n")
		}
		b.WriteString(small.Render("Enter: continue · Esc: quit") + "\n")
		return b.String()
	}

	var b strings.Builder
	b.WriteString(title.Render("omarchy-wled · WLED color sync") + "\n\n")
	b.WriteString(lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Configuration") + "\n")
	b.WriteString(m.renderLabeled("WLED IP / Host", m.mainTI.View(), m.focus == focusIP) + "\n")
	b.WriteString(m.renderLabeled("Color source", m.renderSourceRow(), m.focus == focusSource) + "\n")
	if m.sourceIx == sourceIndexWallpaper {
		glabel := "Off"
		if m.gradientOn {
			glabel = "On (left→right strip)"
		}
		b.WriteString(m.renderLabeled("Wallpaper gradient", glabel+" (Space)", m.focus == focusGradient) + "\n")
		if m.gradientOn {
			slabel := "Average (full height)"
			if m.gradientSampleIsRow {
				slabel = "Row (scanline)"
			}
			b.WriteString(m.renderLabeled("Gradient sample", slabel+" (←/→ Space)", m.focus == focusGradientSample) + "\n")
			if m.gradientSampleIsRow {
				b.WriteString(m.renderLabeled(
					"Gradient row (0=top·100=bottom)",
					fmt.Sprintf("%d%% %s", m.gradientRowPct, m.renderBar(m.gradientRowPct, 100)),
					m.focus == focusGradientRow,
				) + "\n")
			}
		}
	}
	b.WriteString(m.renderLabeled(fmt.Sprintf("Brightness: %d%%", m.brightPct), m.renderBar(m.brightPct, 100), m.focus == focusBrightness) + "\n")
	b.WriteString(m.renderLabeled(fmt.Sprintf("Saturation: %.2f×", float64(m.satPct)/100.0), m.renderBar(m.satPct, 200), m.focus == focusSaturation) + "\n\n")

	b.WriteString(lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Service") + "\n")
	svcLabel := "Off"
	if m.serviceOn {
		svcLabel = "On"
	}
	b.WriteString(m.renderLabeled("Auto-start", svcLabel+" (←/→ or Space when focused)", m.focus == focusService) + "\n\n")

	b.WriteString(lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Current color") + "\n")
	if m.previewIsGradient {
		r0, g0, b0 := m.previewRGB[0], m.previewRGB[1], m.previewRGB[2]
		r1, g1, b1 := m.previewRGBEnd[0], m.previewRGBEnd[1], m.previewRGBEnd[2]
		h0 := fmt.Sprintf("#%02x%02x%02x", r0, g0, b0)
		h1 := fmt.Sprintf("#%02x%02x%02x", r1, g1, b1)
		s0 := lipgloss.NewStyle().Foreground(lipgloss.Color(h0)).Bold(true)
		s1 := lipgloss.NewStyle().Foreground(lipgloss.Color(h1)).Bold(true)
		line := s0.Render(fmt.Sprintf("rgb(%d,%d,%d) %s", r0, g0, b0, h0)) +
			lipgloss.NewStyle().Foreground(lipgloss.Color("#888")).Render(" → ") +
			s1.Render(fmt.Sprintf("rgb(%d,%d,%d) %s", r1, g1, b1, h1))
		b.WriteString("  " + line + "\n\n")
	} else {
		r0, g0, b0 := m.previewRGB[0], m.previewRGB[1], m.previewRGB[2]
		hex := fmt.Sprintf("#%02x%02x%02x", r0, g0, b0)
		swatch := lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Bold(true)
		b.WriteString(swatch.Render(fmt.Sprintf("  rgb(%d, %d, %d)  %s", r0, g0, b0, hex)) + "\n\n")
	}

	saveBtn := "[ Save ]"
	quitBtn := "[ Quit ]"
	if m.focus == focusSave {
		saveBtn = lipgloss.NewStyle().Reverse(true).Render(saveBtn)
	}
	if m.focus == focusQuit {
		quitBtn = lipgloss.NewStyle().Reverse(true).Render(quitBtn)
	}
	b.WriteString(lipgloss.NewStyle().Width(m.width).Align(lipgloss.Center).Render(saveBtn+"  "+quitBtn) + "\n")

	statStyle := lipgloss.NewStyle().Width(m.width).Align(lipgloss.Center)
	switch {
	case m.previewErr != "":
		b.WriteString(statStyle.Foreground(errColor).Render(m.previewErr) + "\n")
	case m.toast != "":
		if m.toastErr {
			b.WriteString(statStyle.Foreground(errColor).Render(m.toast) + "\n")
		} else {
			b.WriteString(statStyle.Foreground(okColor).Render(m.toast) + "\n")
		}
	}
	b.WriteString(small.Render("tab/shift+tab focus · ←/→ adjust · space service · s save · q quit") + "\n")
	return b.String()
}

func (m *tuiModel) renderLabeled(label, field string, focused bool) string {
	st := lipgloss.NewStyle().Width(22)
	l := st.Render(label + ":")
	body := field
	if focused {
		body = lipgloss.NewStyle().Reverse(true).Render(field)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, l, " ", body)
}

func (m *tuiModel) renderSourceRow() string {
	parts := make([]string, len(sourceLabels))
	for i, lab := range sourceLabels {
		mark := " "
		if i == m.sourceIx {
			mark = "■"
		}
		parts[i] = fmt.Sprintf("%s %s", mark, lab)
	}
	return strings.Join(parts, "  ")
}

func (m *tuiModel) renderBar(val, max int) string {
	w := 24
	filled := val * w / max
	if filled > w {
		filled = w
	}
	var sb strings.Builder
	for i := 0; i < w; i++ {
		if i < filled {
			sb.WriteRune('█')
		} else {
			sb.WriteRune('░')
		}
	}
	return sb.String()
}
