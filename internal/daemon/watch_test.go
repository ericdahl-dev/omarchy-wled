package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ericdahl-dev/omarchy-wled/internal/daemon"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wledtest"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func accent(hex string) string { return "accent = \"#" + hex + "\"\n" }

// watchTheme runs the real watcher on an Omarchy tree in a temp HOME and waits for the first push.
func watchTheme(t *testing.T, hex string) *wledtest.Server {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	paths.Init()
	write(t, paths.ThemeNameFile, "one")
	if hex != "" {
		write(t, paths.ColorsToml, accent(hex))
	}
	srv := wledtest.Start(t, 0)
	s := newSyncer(&source.ThemeEntry{TomlKey: "accent"}, srv)
	startWatching(t, s)
	if hex != "" {
		wantColor(t, srv, hex)
	}
	time.Sleep(100 * time.Millisecond) // let the watcher start
	return srv
}

func wantColor(t *testing.T, srv *wledtest.Server, hex string) {
	t.Helper()
	select {
	case got := <-srv.Posts:
		if s := wledtest.SolidHex(got); s != hex {
			t.Fatalf("got color %s, want %s", s, hex)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("color %s never came", hex)
	}
}

func TestWatch_InPlaceEditOfColorsToml(t *testing.T) {
	srv := watchTheme(t, "ff0000")
	write(t, paths.ColorsToml, accent("00ff00"))
	wantColor(t, srv, "00ff00")
	write(t, paths.ColorsToml, accent("0000ff"))
	wantColor(t, srv, "0000ff")
}

func TestWatch_EditAfterThemeFolderWasReplaced(t *testing.T) {
	srv := watchTheme(t, "ff0000")
	theme := filepath.Dir(paths.ColorsToml)
	next := theme + "-next"
	write(t, filepath.Join(next, "colors.toml"), accent("00ff00"))
	if err := os.RemoveAll(theme); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, theme); err != nil {
		t.Fatal(err)
	}
	write(t, paths.ThemeNameFile, "two")
	wantColor(t, srv, "00ff00")
	write(t, paths.ColorsToml, accent("0000ff"))
	wantColor(t, srv, "0000ff")
}

func TestWatch_ThemeFolderAppearsLater(t *testing.T) {
	old := daemon.RetryInterval
	daemon.RetryInterval = time.Minute // so only the watcher can notice
	t.Cleanup(func() { daemon.RetryInterval = old })
	srv := watchTheme(t, "")
	write(t, paths.ColorsToml, accent("00ff00"))
	wantColor(t, srv, "00ff00")
}

func TestWatch_ThemeFolderIsASymlink(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fsnotify names events after the link target on kqueue")
	}
	srv := watchTheme(t, "ff0000")
	theme := filepath.Dir(paths.ColorsToml)
	other := filepath.Join(t.TempDir(), "other")
	write(t, filepath.Join(other, "colors.toml"), accent("00ff00"))
	if err := os.RemoveAll(theme); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, theme); err != nil {
		t.Fatal(err)
	}
	wantColor(t, srv, "00ff00")
	write(t, filepath.Join(other, "colors.toml"), accent("0000ff"))
	wantColor(t, srv, "0000ff")
}

func TestWatch_MissingOmarchyFolderIsAnError(t *testing.T) {
	srv := wledtest.Start(t, 0)
	s := newSyncer(&steadySource{dir: filepath.Join(t.TempDir(), "missing")}, srv)
	if err := daemon.RunFsnotifyLoop(context.Background(), s); err == nil {
		t.Error("want an error, so that the caller can poll")
	}
}
