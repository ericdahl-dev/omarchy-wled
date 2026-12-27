// Package source maps Omarchy files (theme colors vs wallpaper) onto LED colors + the paths to watch.
package source

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ericdahl-dev/omarchy-wled/internal/color"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/wallpaper"
)

// Source gives LED colors and says which files they come from.
type Source interface {
	// Read returns the one color that stands for the source.
	Read() ([3]uint8, error)
	// ReadStrip returns one color per LED, or an error if the source has no gradient.
	ReadStrip(leds int) ([][3]uint8, error)
	// WatchPaths lists every path whose change can change the colors. A folder that gets
	// replaced as a whole is listed too, before the files in it.
	WatchPaths() []string
	// Sentinel returns a string that changes when the underlying theme/wallpaper state changes.
	// The daemon’s poll fallback compares it once per second when fsnotify is unavailable.
	Sentinel() (string, error)
}

// ThemeEntry reads one named entry from the active Omarchy colors.toml.
type ThemeEntry struct {
	TomlKey string
}

// Read returns the theme color at paths.ColorsToml.
func (s *ThemeEntry) Read() ([3]uint8, error) {
	return color.NamedHexFromColorsToml(s.TomlKey, paths.ColorsToml)
}

// ReadStrip fails: a theme entry is a single color.
func (s *ThemeEntry) ReadStrip(int) ([][3]uint8, error) {
	return nil, errors.New("gradient requires wallpaper source")
}

// WatchPaths covers a theme switch, which may replace the theme folder, and an edit of colors.toml.
func (s *ThemeEntry) WatchPaths() []string {
	return []string{paths.ThemeNameFile, filepath.Dir(paths.ColorsToml), paths.ColorsToml}
}

// Sentinel fingerprints theme.name and colors.toml mtimes so polling catches either changing, or going missing.
func (s *ThemeEntry) Sentinel() (string, error) {
	var fingerprint string
	for _, path := range []string{paths.ThemeNameFile, paths.ColorsToml} {
		info, err := os.Stat(path)
		switch {
		case err == nil:
			fingerprint += strconv.FormatInt(info.ModTime().UnixNano(), 10) + ":"
		case errors.Is(err, fs.ErrNotExist):
			fingerprint += "missing:"
		default:
			return "", err
		}
	}
	return fingerprint, nil
}

// Wallpaper reads the image behind Omarchy’s background symlink.
type Wallpaper struct {
	Sample wallpaper.GradientSampleKind // how ReadStrip reduces a column to one color
	Row    int                          // 0–100, for wallpaper.GradientSampleRow
}

// Read averages the whole image.
func (s *Wallpaper) Read() ([3]uint8, error) {
	return wallpaper.AverageSRGBFromFile(wallpaper.CurrentSymlink())
}

// ReadStrip samples the image from left to right.
func (s *Wallpaper) ReadStrip(leds int) ([][3]uint8, error) {
	return wallpaper.ColumnStripForLEDCount(wallpaper.CurrentSymlink(), leds, s.Sample, s.Row)
}

// WatchPaths is the symlink itself; Omarchy points it at another image.
func (s *Wallpaper) WatchPaths() []string {
	return []string{wallpaper.CurrentSymlink()}
}

// Sentinel is the readlink target so a switch to another image retriggers even if mtimes are weird.
func (s *Wallpaper) Sentinel() (string, error) {
	wallpaperTargetPath, err := os.Readlink(wallpaper.CurrentSymlink())
	if err != nil {
		return "", err
	}
	return wallpaperTargetPath, nil
}

// FromFlag builds the concrete source for CLI/TUI names (accent, fg, foreground, bg).
// sample and row say how the wallpaper gradient is taken; other sources ignore them.
func FromFlag(sourceName string, sample wallpaper.GradientSampleKind, row int) Source {
	switch sourceName {
	case "bg":
		return &Wallpaper{Sample: sample, Row: row}
	case "fg", "foreground":
		return &ThemeEntry{TomlKey: "foreground"}
	default:
		return &ThemeEntry{TomlKey: "accent"}
	}
}
