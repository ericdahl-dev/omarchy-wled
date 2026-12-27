package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/ericdahl-dev/omarchy-wled/internal/config"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/push"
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

// Messages from work that runs outside Update.
type (
	previewTickMsg   struct{ scheduleID int }
	serviceActiveMsg struct{ active bool }
	setupSavedMsg    struct {
		settings config.Settings
		err      error
	}
	pushedMsg struct {
		result push.Result
		err    error
	}
	// jobDoneMsg ends a save or a service change.
	jobDoneMsg struct {
		toast     string
		isErr     bool
		serviceOn *bool // nil when unchanged
		preview   bool  // push again
	}
)

// tuiModel is the screen. Update never waits: WLED requests, saves and systemctl run as commands.
type tuiModel struct {
	screen   tuiScreen
	width    int
	setupTI  textinput.Model
	mainTI   textinput.Model
	form     tuiForm
	errSetup string

	serviceOn bool

	pusher            *push.Pusher // used by one command at a time, see pushing
	pushing           bool
	pushAgain         bool // the form changed while pushing
	previewRGB        [3]uint8
	previewRGBEnd     [3]uint8
	previewIsGradient bool
	previewErr        string // WLED / read errors (cleared on successful preview)
	// previewScheduleID increments on each schedulePreview; the tick message carries a copy.
	// A tick is stale if its ID does not match (a newer preview was scheduled).
	previewScheduleID int

	working  bool             // a save or a service change is running
	saveNext *config.Settings // save this when it is done
	quitting bool             // quit when it is done
	toast    string           // save / service messages
	toastErr bool
}

// newTuiModel starts from the saved settings; loadErr is shown, not fatal, so the user can fix it here.
func newTuiModel(saved config.Settings, loadErr error) *tuiModel {
	m := &tuiModel{width: 80, pusher: &push.Pusher{}}
	if loadErr != nil {
		m.errSetup = loadErr.Error()
		m.setToast(loadErr.Error(), true)
	}
	if saved.IP == "" {
		m.form = tuiForm{settings: saved}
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

// showMain fills the form from saved and shows it.
func (m *tuiModel) showMain(saved config.Settings) {
	m.form = newTuiForm(saved)
	m.screen = tuiScreenMain
	m.mainTI = textinput.New()
	m.mainTI.SetValue(saved.IP)
	m.mainTI.CharLimit = 255
	m.mainTI.Focus()
}

func (m *tuiModel) Init() tea.Cmd {
	if m.screen == tuiScreenSetup {
		return m.setupTI.Focus()
	}
	return m.startMain()
}

func (m *tuiModel) startMain() tea.Cmd {
	ip := m.form.settings.IP
	return tea.Batch(
		textinput.Blink,
		func() tea.Msg { return serviceActiveMsg{active: newServiceController(ip).IsActive()} },
		m.schedulePreview(),
	)
}

func (m *tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil

	case tea.KeyMsg:
		if k := msg.String(); k == "ctrl+c" || k == "esc" {
			return m, m.quit()
		}
		if m.screen == tuiScreenSetup {
			return m, m.updateSetupKey(msg)
		}
		return m, m.updateMainKey(msg)

	case setupSavedMsg:
		m.working = false
		if msg.err != nil {
			m.quitting = false
			m.errSetup = msg.err.Error()
			return m, nil
		}
		if m.quitting {
			return m, tea.Quit
		}
		m.showMain(msg.settings)
		return m, m.startMain()

	case serviceActiveMsg:
		m.serviceOn = msg.active
		return m, nil

	case previewTickMsg:
		if msg.scheduleID != m.previewScheduleID {
			return m, nil
		}
		return m, m.startPreview()

	case pushedMsg:
		return m, m.finishPreview(msg)

	case jobDoneMsg:
		return m, m.finishJob(msg)
	}

	var cmd tea.Cmd
	if m.screen == tuiScreenSetup {
		m.setupTI, cmd = m.setupTI.Update(msg)
	} else if m.form.focus == focusIP {
		m.mainTI, cmd = m.mainTI.Update(msg)
	}
	return m, cmd
}

func (m *tuiModel) updateSetupKey(msg tea.KeyMsg) tea.Cmd {
	if m.working {
		return nil
	}
	if msg.String() != "enter" {
		var cmd tea.Cmd
		m.setupTI, cmd = m.setupTI.Update(msg)
		return cmd
	}
	m.form.setIP(m.setupTI.Value())
	settings := m.form.settings
	if settings.IP == "" {
		m.errSetup = "IP address is required."
		return nil
	}
	m.errSetup = ""
	m.working = true
	return func() tea.Msg { return setupSavedMsg{settings, settings.Save(paths.ConfigPath)} }
}

func (m *tuiModel) updateMainKey(msg tea.KeyMsg) tea.Cmd {
	switch m.form.key(msg.String()) {
	case formMoved:
		if m.form.focus == focusIP {
			return m.mainTI.Focus()
		}
		m.mainTI.Blur()
	case formText:
		var cmd tea.Cmd
		m.mainTI, cmd = m.mainTI.Update(msg)
		m.form.setIP(m.mainTI.Value())
		return tea.Batch(cmd, m.schedulePreview())
	case formChanged:
		return m.schedulePreview()
	case formSave:
		return m.save()
	case formToggleService:
		return m.toggleService()
	case formQuit:
		return m.quit()
	}
	return nil
}

// quit lets a running save finish first. A second quit does not wait.
func (m *tuiModel) quit() tea.Cmd {
	if m.working && !m.quitting {
		m.quitting = true
		m.setToast("Finishing… press again to quit now.", false)
		return nil
	}
	return tea.Quit
}

func (m *tuiModel) schedulePreview() tea.Cmd {
	m.previewScheduleID++
	id := m.previewScheduleID
	return tea.Tick(80*time.Millisecond, func(t time.Time) tea.Msg {
		return previewTickMsg{scheduleID: id}
	})
}

// startPreview pushes the form's settings, or remembers to do so when the running push is done.
func (m *tuiModel) startPreview() tea.Cmd {
	settings, err := m.form.checked()
	if err != nil {
		m.pushAgain = false
		m.previewErr = err.Error()
		return nil
	}
	if m.pushing {
		m.pushAgain = true
		return nil
	}
	m.pushing = true
	pusher := m.pusher
	return func() tea.Msg {
		result, err := pusher.Push(colorSource(settings), pushSettings(settings))
		return pushedMsg{result, err}
	}
}

func (m *tuiModel) finishPreview(msg pushedMsg) tea.Cmd {
	m.pushing = false
	if _, err := m.form.checked(); err == nil { // else the form's own error stays
		m.previewErr = ""
		if msg.err != nil {
			m.previewErr = msg.err.Error()
		}
	}
	// The colors are known even when WLED could not be reached.
	if colors := msg.result.Colors; len(colors) > 0 {
		m.previewRGB, m.previewRGBEnd = colors[0], colors[len(colors)-1]
		m.previewIsGradient = msg.result.Gradient
	}
	if m.pushAgain {
		m.pushAgain = false
		return m.startPreview()
	}
	return nil
}

func (m *tuiModel) setToast(msg string, isErr bool) {
	m.toast = msg
	m.toastErr = isErr
}

// save writes the form's settings, now or after the job that is running.
func (m *tuiModel) save() tea.Cmd {
	settings, err := m.form.checked()
	if err != nil {
		m.setToast(err.Error(), true)
		return nil
	}
	if m.working {
		m.saveNext = &settings
		return nil
	}
	return m.startJob("Saving…", func() jobDoneMsg { return saveSettings(settings) })
}

func (m *tuiModel) toggleService() tea.Cmd {
	settings, err := m.form.checked()
	if err != nil {
		m.setToast(err.Error(), true)
		return nil
	}
	if m.working {
		return nil
	}
	on := !m.serviceOn
	return m.startJob("Changing service…", func() jobDoneMsg { return switchService(settings, on) })
}

func (m *tuiModel) startJob(toast string, job func() jobDoneMsg) tea.Cmd {
	m.working = true
	m.setToast(toast, false)
	return func() tea.Msg { return job() }
}

func (m *tuiModel) finishJob(msg jobDoneMsg) tea.Cmd {
	m.working = false
	m.previewErr = "" // it would hide the message
	m.setToast(msg.toast, msg.isErr)
	if msg.serviceOn != nil {
		m.serviceOn = *msg.serviceOn
	}
	if next := m.saveNext; next != nil {
		m.saveNext = nil
		return m.startJob("Saving…", func() jobDoneMsg { return saveSettings(*next) })
	}
	if m.quitting && !msg.isErr {
		return tea.Quit
	}
	m.quitting = false // stay, so that the error is seen
	if msg.preview {
		return m.schedulePreview()
	}
	return nil
}

// saveSettings writes config.toml and restarts the service if it runs.
func saveSettings(settings config.Settings) jobDoneMsg {
	if err := settings.Save(paths.ConfigPath); err != nil {
		return jobDoneMsg{toast: err.Error(), isErr: true}
	}
	service := newServiceController(settings.IP)
	if !service.IsActive() {
		return jobDoneMsg{toast: "Configuration saved.", preview: true}
	}
	if err := service.Restart(); err != nil {
		return jobDoneMsg{toast: fmt.Sprintf("Saved (service restart failed: %v)", err), isErr: true}
	}
	return jobDoneMsg{toast: "Saved and service restarted.", preview: true}
}

// switchService saves, because the service reads config.toml, and then starts or stops the service.
func switchService(settings config.Settings, on bool) jobDoneMsg {
	if err := settings.Save(paths.ConfigPath); err != nil {
		return jobDoneMsg{toast: err.Error(), isErr: true}
	}
	service := newServiceController(settings.IP)
	change, toast := service.Disable, "Service stopped and disabled: "+settings.IP
	if on {
		change, toast = service.Enable, "Settings saved — service started: omarchy-wled → "+settings.IP
	}
	if err := change(); err != nil {
		return jobDoneMsg{toast: fmt.Sprintf("Service error: %v", err), isErr: true}
	}
	return jobDoneMsg{toast: toast, serviceOn: &on}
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

	form := &m.form
	var b strings.Builder
	b.WriteString(title.Render("omarchy-wled · WLED color sync") + "\n\n")
	b.WriteString(lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Configuration") + "\n")
	b.WriteString(m.renderLabeled("WLED IP / Host", m.mainTI.View(), form.focus == focusIP) + "\n")
	b.WriteString(m.renderLabeled("Color source", m.renderSourceRow(), form.focus == focusSource) + "\n")
	if form.shows(focusGradient) {
		glabel := "Off"
		if form.settings.Gradient {
			glabel = "On (left→right strip)"
		}
		b.WriteString(m.renderLabeled("Wallpaper gradient", glabel+" (Space)", form.focus == focusGradient) + "\n")
		if form.shows(focusGradientSample) {
			slabel := "Average (full height)"
			if form.shows(focusGradientRow) {
				slabel = "Row (scanline)"
			}
			b.WriteString(m.renderLabeled("Gradient sample", slabel+" (←/→ Space)", form.focus == focusGradientSample) + "\n")
			if form.shows(focusGradientRow) {
				b.WriteString(m.renderLabeled(
					"Gradient row (0=top·100=bottom)",
					fmt.Sprintf("%d%% %s", form.settings.GradientRow, m.renderBar(form.settings.GradientRow, 100)),
					form.focus == focusGradientRow,
				) + "\n")
			}
		}
	}
	b.WriteString(m.renderLabeled(fmt.Sprintf("Brightness: %d%%", form.brightnessPct()), m.renderBar(form.brightnessPct(), 100), form.focus == focusBrightness) + "\n")
	b.WriteString(m.renderLabeled(fmt.Sprintf("Saturation: %.2f×", float64(form.saturationPct())/100.0), m.renderBar(form.saturationPct(), 200), form.focus == focusSaturation) + "\n\n")

	b.WriteString(lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Service") + "\n")
	svcLabel := "Off"
	if m.serviceOn {
		svcLabel = "On"
	}
	b.WriteString(m.renderLabeled("Auto-start", svcLabel+" (Space)", form.focus == focusService) + "\n\n")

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
	if form.focus == focusSave {
		saveBtn = lipgloss.NewStyle().Reverse(true).Render(saveBtn)
	}
	if form.focus == focusQuit {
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
	parts := make([]string, len(tuiSources))
	for i, src := range tuiSources {
		mark := " "
		if i == m.form.sourceIndex() {
			mark = "■"
		}
		parts[i] = fmt.Sprintf("%s %s", mark, src.label)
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
