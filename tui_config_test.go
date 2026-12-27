package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrightnessPct(t *testing.T) {
	if brightness255ToPct(255) != 100 {
		t.Errorf("100%%")
	}
	if brightnessPctTo255(50) != 128 && brightnessPctTo255(50) != 127 {
		// 50% of 255 = 127.5 -> 128
	}
	if b := brightnessPctTo255(50); b < 127 || b > 128 {
		t.Errorf("50%% -> %d", b)
	}
}

func TestServiceEnableWritesExecStart(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	var calls [][]string
	testSystemctl = func(name string, arg ...string) int {
		calls = append(calls, append([]string{name}, arg...))
		return 0
	}
	t.Cleanup(func() { testSystemctl = nil })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}

	sc := newServiceController("192.168.1.1")
	if err := sc.Enable(); err != nil {
		t.Fatal(err)
	}

	unitPath := filepath.Join(tmp, ".config/systemd/user/omarchy-wled.service")
	data, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "ExecStart="+exe) {
		t.Errorf("unit missing ExecStart=%s:\n%s", exe, data)
	}

	found := false
	for _, c := range calls {
		if len(c) >= 4 && c[0] == "systemctl" && c[1] == "--user" && c[2] == "enable" && c[3] == "--now" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected enable --now in %#v", calls)
	}
}

func TestStaticUnitExecStartLooksLikeLegacyPython(t *testing.T) {
	if !staticUnitExecStartLooksLikeLegacyPython([]byte("[Service]\nExecStart=/usr/bin/python3 -m omarchy_wled\n")) {
		t.Fatal("python module")
	}
	if !staticUnitExecStartLooksLikeLegacyPython([]byte("ExecStart=/home/u/.local/bin/omarchy-wled-tui\n")) {
		t.Fatal("tui entry")
	}
	if staticUnitExecStartLooksLikeLegacyPython([]byte("ExecStart=/home/u/.local/bin/omarchy-wled\n")) {
		t.Fatal("go binary path should not match")
	}
}

func TestEnableRemovesOmarchyWledTemplateInstances(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	wants := filepath.Join(tmp, ".config/systemd/user/default.target.wants")
	if err := os.MkdirAll(wants, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(wants, "omarchy-wled@192.168.99.1.service")
	if err := os.WriteFile(legacy, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}

	var calls [][]string
	testSystemctl = func(name string, arg ...string) int {
		calls = append(calls, append([]string{name}, arg...))
		return 0
	}
	t.Cleanup(func() { testSystemctl = nil })

	sc := newServiceController("10.0.0.1")
	if err := sc.Enable(); err != nil {
		t.Fatal(err)
	}

	found := false
	for _, c := range calls {
		if len(c) >= 5 && c[0] == "systemctl" && c[2] == "disable" && c[3] == "--now" && c[4] == "omarchy-wled@192.168.99.1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected disable legacy template, calls=%#v", calls)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("legacy symlink file should be removed")
	}
}

func TestEnableRemovesPythonStaticUnitBeforeInstall(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	udir := filepath.Join(tmp, ".config/systemd/user")
	if err := os.MkdirAll(udir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldUnit := filepath.Join(udir, "omarchy-wled.service")
	py := `[Service]
ExecStart=/usr/bin/python3 -m omarchy_wled --watch
`
	if err := os.WriteFile(oldUnit, []byte(py), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls [][]string
	testSystemctl = func(name string, arg ...string) int {
		calls = append(calls, append([]string{name}, arg...))
		return 0
	}
	t.Cleanup(func() { testSystemctl = nil })

	sc := newServiceController("10.0.0.1")
	if err := sc.Enable(); err != nil {
		t.Fatal(err)
	}

	disableStatic := false
	for _, c := range calls {
		if len(c) >= 5 && c[0] == "systemctl" && c[4] == "omarchy-wled" &&
			c[2] == "disable" && c[3] == "--now" {
			disableStatic = true
		}
	}
	if !disableStatic {
		t.Fatalf("expected disable omarchy-wled for python unit, calls=%#v", calls)
	}
	data, err := os.ReadFile(oldUnit)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "python") {
		t.Fatal("unit should be replaced with Go binary ExecStart")
	}
}

func TestServiceDisableCommand(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	var last []string
	testSystemctl = func(name string, arg ...string) int {
		last = append([]string{name}, arg...)
		return 0
	}
	t.Cleanup(func() { testSystemctl = nil })

	sc := newServiceController("10.0.0.1")
	if err := sc.Disable(); err != nil {
		t.Fatal(err)
	}
	want := []string{"systemctl", "--user", "disable", "--now", "omarchy-wled"}
	if len(last) != len(want) {
		t.Fatalf("got %#v", last)
	}
	for i := range want {
		if last[i] != want[i] {
			t.Errorf("idx %d: got %q want %q", i, last[i], want[i])
		}
	}
}
