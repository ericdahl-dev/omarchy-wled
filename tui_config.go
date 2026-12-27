package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func brightnessPctTo255(pct int) int {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return int(float64(pct)/100.0*255 + 0.5)
}

func brightness255ToPct(b int) int {
	if b < 0 {
		b = 0
	}
	if b > 255 {
		b = 255
	}
	return int(float64(b)/255.0*100 + 0.5)
}

// ---------------------------------------------------------------------------
// systemd user unit (same intent as Python ServiceController; ExecStart is resolved)
// ---------------------------------------------------------------------------

const userSystemdDir = ".config/systemd/user"

// systemctlRunner runs a systemctl command; swap in tests.
type systemctlRunner func(name string, arg ...string) int

func defaultSystemctlRunner() systemctlRunner {
	return func(name string, arg ...string) int {
		cmd := exec.Command(name, arg...)
		cmd.Stdout = nil
		cmd.Stderr = nil
		err := cmd.Run()
		if err == nil {
			return 0
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
}

// serviceController manages the static user unit omarchy-wled.service.
type serviceController struct {
	ip     string
	system systemctlRunner
}

// userHome returns $HOME at call time (for tests that t.Setenv("HOME", ...)).
func userHome() string {
	h := os.Getenv("HOME")
	if h == "" {
		return "/"
	}
	return h
}

// testSystemctl overrides systemctl for tests (nil = real systemctl).
var testSystemctl systemctlRunner

func newServiceController(ip string) *serviceController {
	run := defaultSystemctlRunner()
	if testSystemctl != nil {
		run = testSystemctl
	}
	return &serviceController{ip: ip, system: run}
}

func (s *serviceController) installUnitFile(execPath string) error {
	dir := filepath.Join(userHome(), userSystemdDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	unit := filepath.Join(dir, "omarchy-wled.service")
	body := fmt.Sprintf(`[Unit]
Description=Sync Omarchy theme color to WLED
After=network.target graphical-session.target
PartOf=graphical-session.target

[Service]
ExecStart=%s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, execPath)
	if err := os.WriteFile(unit, []byte(body), 0o644); err != nil {
		return err
	}
	_ = s.system("systemctl", "--user", "daemon-reload")
	return nil
}

func (s *serviceController) unitName() string { return "omarchy-wled" }

// cleanupLegacyOmarchyWledUserUnits removes leftover systemd user units from older setups:
// - omarchy-wled@*.service template instances (AUR/README copy-paste)
// - a static omarchy-wled.service whose ExecStart clearly runs the Python stack
func (s *serviceController) cleanupLegacyOmarchyWledUserUnits() {
	base := filepath.Join(userHome(), userSystemdDir)
	for _, pattern := range []string{
		filepath.Join(base, "default.target.wants", "omarchy-wled@*.service"),
		filepath.Join(base, "omarchy-wled@*.service"),
	} {
		matches, _ := filepath.Glob(pattern)
		for _, path := range matches {
			unit := strings.TrimSuffix(filepath.Base(path), ".service")
			_ = s.system("systemctl", "--user", "disable", "--now", unit)
			_ = os.Remove(path)
		}
	}
	path := filepath.Join(base, "omarchy-wled.service")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if !staticUnitExecStartLooksLikeLegacyPython(data) {
		return
	}
	_ = s.system("systemctl", "--user", "disable", "--now", "omarchy-wled")
	_ = os.Remove(path)
}

func staticUnitExecStartLooksLikeLegacyPython(unit []byte) bool {
	for _, line := range strings.Split(string(unit), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		v := strings.ToLower(line)
		if !strings.HasPrefix(v, "execstart=") {
			continue
		}
		return strings.Contains(v, "python") ||
			strings.Contains(v, "pipx") ||
			strings.Contains(v, "pip ") ||
			strings.Contains(v, "uv run") ||
			strings.Contains(v, "omarchy-wled-tui") ||
			strings.Contains(v, "omarchy_wled")
	}
	return false
}

func (s *serviceController) Enable() error {
	s.cleanupLegacyOmarchyWledUserUnits()

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	if err := s.installUnitFile(exe); err != nil {
		return err
	}
	if s.system("systemctl", "--user", "enable", "--now", s.unitName()) != 0 {
		return fmt.Errorf("systemctl enable --now failed")
	}
	return nil
}

func (s *serviceController) Disable() error {
	if s.system("systemctl", "--user", "disable", "--now", s.unitName()) != 0 {
		return fmt.Errorf("systemctl disable --now failed")
	}
	return nil
}

func (s *serviceController) Restart() error {
	if s.system("systemctl", "--user", "restart", s.unitName()) != 0 {
		return fmt.Errorf("systemctl restart failed")
	}
	return nil
}

func (s *serviceController) IsActive() bool {
	return s.system("systemctl", "--user", "is-active", "--quiet", s.unitName()) == 0
}
