package main

import (
	"image"
	imgcolor "image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	themecolor "github.com/ericdahl-dev/omarchy-wled/internal/color"
	"github.com/ericdahl-dev/omarchy-wled/internal/paths"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wallpaper"
)

func TestMain(m *testing.M) {
	paths.Init()
	os.Exit(m.Run())
}

// ---------------------------------------------------------------------------
// NamedHexFromColorsToml
// ---------------------------------------------------------------------------

const validColorsToml = `accent = "#82FB9C"
foreground = "#ddf7ff"
background = "#0B0C16"
`

func writeColorsToml(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "colors.toml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadColorKeyAccent(t *testing.T) {
	p := writeColorsToml(t, validColorsToml)
	got, err := themecolor.NamedHexFromColorsToml("accent", p)
	if err != nil {
		t.Fatal(err)
	}
	want := [3]uint8{130, 251, 156}
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestReadColorKeyForeground(t *testing.T) {
	p := writeColorsToml(t, validColorsToml)
	got, err := themecolor.NamedHexFromColorsToml("foreground", p)
	if err != nil {
		t.Fatal(err)
	}
	want := [3]uint8{221, 247, 255}
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestReadColorKeyMissingKey(t *testing.T) {
	p := writeColorsToml(t, "foreground = \"#ddf7ff\"\n")
	_, err := themecolor.NamedHexFromColorsToml("accent", p)
	if err == nil {
		t.Fatal("expected error for missing key, got nil")
	}
}

func TestReadColorKeyMissingForeground(t *testing.T) {
	p := writeColorsToml(t, "accent = \"#82FB9C\"\n")
	_, err := themecolor.NamedHexFromColorsToml("foreground", p)
	if err == nil {
		t.Fatal("expected error for missing foreground, got nil")
	}
}

// ---------------------------------------------------------------------------
// ScaleSaturation
// ---------------------------------------------------------------------------

func TestApplySaturationFullPreservesColor(t *testing.T) {
	in := [3]uint8{130, 251, 156}
	got := themecolor.ScaleSaturation(in, 1.0)
	if got != in {
		t.Errorf("got %v, want %v", got, in)
	}
}

func TestApplySaturationZeroGreyscale(t *testing.T) {
	got := themecolor.ScaleSaturation([3]uint8{130, 251, 156}, 0.0)
	if got[0] != got[1] || got[1] != got[2] {
		t.Errorf("expected greyscale (all channels equal), got %v", got)
	}
}

func TestApplySaturationClampsAboveOne(t *testing.T) {
	got := themecolor.ScaleSaturation([3]uint8{100, 200, 150}, 999.0)
	for i, c := range got {
		if c > 255 {
			t.Errorf("channel %d out of range: %d", i, c)
		}
	}
}

// relativeSaturation is the HSV "S" component (0..1) for sRGB rgb, matching
// the max-based definition used inside themecolor.ScaleSaturation.
func relativeSaturation(rgb [3]uint8) float64 {
	r := float64(rgb[0]) / 255
	g := float64(rgb[1]) / 255
	b := float64(rgb[2]) / 255
	maxC := math.Max(r, math.Max(g, b))
	minC := math.Min(r, math.Min(g, b))
	if maxC == 0 {
		return 0
	}
	return (maxC - minC) / maxC
}

func TestApplySaturationBoostIncreasesVividness(t *testing.T) {
	c := [3]uint8{150, 180, 160}
	one := themecolor.ScaleSaturation(c, 1.0)
	two := themecolor.ScaleSaturation(c, 2.0)
	s1 := relativeSaturation(one)
	s2 := relativeSaturation(two)
	if s2 < s1 {
		t.Errorf("boost should not lower saturation: s1=%.4f s2=%.4f", s1, s2)
	}
}

// ---------------------------------------------------------------------------
// wallpaper (AverageSRGBFromFile, ColumnStripForLEDCount, …)
// ---------------------------------------------------------------------------

func TestReadBgColorAveragesLinear(t *testing.T) {
	dir := t.TempDir()

	// 2×2 image: top row red, bottom row blue.
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, imgcolor.RGBA{R: 255, A: 255})
	img.Set(1, 0, imgcolor.RGBA{R: 255, A: 255})
	img.Set(0, 1, imgcolor.RGBA{B: 255, A: 255})
	img.Set(1, 1, imgcolor.RGBA{B: 255, A: 255})

	imgPath := filepath.Join(dir, "bg.png")
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, img)
	f.Close()

	link := filepath.Join(dir, "background")
	if err := os.Symlink(imgPath, link); err != nil {
		t.Fatal(err)
	}

	got, err := wallpaper.AverageSRGBFromFile(link)
	if err != nil {
		t.Fatal(err)
	}
	if got[1] != 0 {
		t.Errorf("expected green=0, got %d", got[1])
	}
	// Linear-space average of 255 and 0 under γ=2.2 ≈ 180.
	if got[0] < 170 || got[0] > 190 {
		t.Errorf("expected red≈180 (linear avg), got %d", got[0])
	}
	if got[2] < 170 || got[2] > 190 {
		t.Errorf("expected blue≈180 (linear avg), got %d", got[2])
	}
}

// Half red / half black wallpaper — linear-spot average should be well above naive 127.
func TestWallpaperColumnAverageMapsToLEDs(t *testing.T) {
	dir := t.TempDir()
	// 3×2: three columns (R / G / B); two rows duplicate — column averages stay pure primaries.
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for y := 0; y < 2; y++ {
		img.Set(0, y, imgcolor.RGBA{R: 255, A: 255})
		img.Set(1, y, imgcolor.RGBA{G: 255, A: 255})
		img.Set(2, y, imgcolor.RGBA{B: 255, A: 255})
	}
	imgPath := filepath.Join(dir, "cols.png")
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	link := filepath.Join(dir, "background")
	if err := os.Symlink(imgPath, link); err != nil {
		t.Fatal(err)
	}
	colors, err := wallpaper.ColumnStripForLEDCount(link, 3, wallpaper.GradientSampleAverage, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(colors) != 3 {
		t.Fatalf("want 3 samples, got %d", len(colors))
	}
	if colors[0][0] <= colors[0][2] {
		t.Errorf("first LED should read redder than blue: %v", colors[0])
	}
	if colors[2][2] <= colors[2][0] {
		t.Errorf("last LED should read bluer than red: %v", colors[2])
	}
}

func TestWallpaperGradientScanlineDiffersByRow(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for x := 0; x < 3; x++ {
		img.Set(x, 0, imgcolor.RGBA{R: uint8(50 + x*80), A: 255})
		img.Set(x, 1, imgcolor.RGBA{B: uint8(50 + x*80), A: 255})
	}
	imgPath := filepath.Join(dir, "rows.png")
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	link := filepath.Join(dir, "background")
	if err := os.Symlink(imgPath, link); err != nil {
		t.Fatal(err)
	}
	top, err := wallpaper.ColumnStripForLEDCount(link, 3, wallpaper.GradientSampleRow, 0)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := wallpaper.ColumnStripForLEDCount(link, 3, wallpaper.GradientSampleRow, 100)
	if err != nil {
		t.Fatal(err)
	}
	if top[0][0] <= top[0][2] {
		t.Errorf("top scanline strip should be red-heavy at left: %v", top[0])
	}
	if bot[0][2] <= bot[0][0] {
		t.Errorf("bottom scanline strip should be blue-heavy at left: %v", bot[0])
	}
}

func TestReadBgGradientHorizontalHalves(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.Set(x, y, imgcolor.RGBA{R: 255, A: 255})
		}
		for x := 2; x < 4; x++ {
			img.Set(x, y, imgcolor.RGBA{B: 255, A: 255})
		}
	}
	imgPath := filepath.Join(dir, "bg.png")
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	link := filepath.Join(dir, "background")
	if err := os.Symlink(imgPath, link); err != nil {
		t.Fatal(err)
	}
	left, right, err := wallpaper.LeftRightHalvesLinearAvg(link)
	if err != nil {
		t.Fatal(err)
	}
	if left[0] <= left[2] {
		t.Errorf("expected red-dominant left half, got %v", left)
	}
	if right[2] <= right[0] {
		t.Errorf("expected blue-dominant right half, got %v", right)
	}
}

func TestReadBgColorStripLinearAvgBrighterThanNaive(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, imgcolor.RGBA{R: 255, A: 255})
	img.Set(1, 0, imgcolor.RGBA{A: 255})
	imgPath := filepath.Join(dir, "bg.png")
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	link := filepath.Join(dir, "background")
	if err := os.Symlink(imgPath, link); err != nil {
		t.Fatal(err)
	}
	got, err := wallpaper.AverageSRGBFromFile(link)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] <= 150 {
		t.Errorf("expected linear avg red > 150 (naive sRGB would be ~127), got %d", got[0])
	}
}

// ---------------------------------------------------------------------------
// source.FromFlag, Source.IsTrigger
// ---------------------------------------------------------------------------

func TestMakeSourceAccent(t *testing.T) {
	src := source.FromFlag("accent")
	ts, ok := src.(*source.ThemeEntry)
	if !ok {
		t.Fatalf("expected *source.ThemeEntry, got %T", src)
	}
	if ts.TomlKey != "accent" {
		t.Errorf("expected TomlKey=accent, got %s", ts.TomlKey)
	}
}

func TestMakeSourceFg(t *testing.T) {
	src := source.FromFlag("fg")
	ts, ok := src.(*source.ThemeEntry)
	if !ok {
		t.Fatalf("expected *source.ThemeEntry, got %T", src)
	}
	if ts.TomlKey != "foreground" {
		t.Errorf("expected TomlKey=foreground, got %s", ts.TomlKey)
	}
}

func TestMakeSourceForegroundAlias(t *testing.T) {
	src := source.FromFlag("foreground")
	ts, ok := src.(*source.ThemeEntry)
	if !ok {
		t.Fatalf("expected *source.ThemeEntry, got %T", src)
	}
	if ts.TomlKey != "foreground" {
		t.Errorf("expected TomlKey=foreground, got %s", ts.TomlKey)
	}
}

func TestMakeSourceBg(t *testing.T) {
	src := source.FromFlag("bg")
	if _, ok := src.(*source.WallpaperAverage); !ok {
		t.Fatalf("expected *source.WallpaperAverage, got %T", src)
	}
}

func TestThemeSourceIsTriggerOnThemeNameFile(t *testing.T) {
	src := &source.ThemeEntry{TomlKey: "accent"}
	if !src.IsTrigger(paths.ThemeNameFile) {
		t.Errorf("expected IsTrigger(%s) to be true", paths.ThemeNameFile)
	}
}

func TestThemeSourceIsTriggerOnColorsToml(t *testing.T) {
	src := &source.ThemeEntry{TomlKey: "accent"}
	if !src.IsTrigger(paths.ColorsToml) {
		t.Errorf("expected IsTrigger(%s) to be true", paths.ColorsToml)
	}
}

func TestBgSourceIsTriggerOnBackgroundLink(t *testing.T) {
	src := &source.WallpaperAverage{}
	if !src.IsTrigger(paths.BackgroundLink) {
		t.Errorf("expected IsTrigger(%s) to be true", paths.BackgroundLink)
	}
	if src.IsTrigger("/some/other/path") {
		t.Error("expected IsTrigger on unrelated path to be false")
	}
}

// ---------------------------------------------------------------------------
// parseArgs / version
// ---------------------------------------------------------------------------

func TestParseArgsVersionShortFlag(t *testing.T) {
	opts, err := parseArgs([]string{"-v"}, map[string]string{}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.showVersion {
		t.Fatal("showVersion: want true")
	}
	if opts.wledIP != "" {
		t.Fatalf("wledIP: want empty when only -v, got %q", opts.wledIP)
	}
}

func TestParseArgsVersionLongFlag(t *testing.T) {
	opts, err := parseArgs([]string{"-version"}, map[string]string{}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.showVersion {
		t.Fatal("showVersion: want true")
	}
}

func TestParseArgsUnknownFlag(t *testing.T) {
	_, err := parseArgs([]string{"-notreal"}, map[string]string{}, io.Discard)
	if err == nil {
		t.Fatal("expected error for unknown flag")
	}
	if !strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCliGradientRequiresBg(t *testing.T) {
	if err := validateCli(&cliOpts{bgGradient: true, sourceName: "accent"}); err == nil {
		t.Fatal("expected error when -gradient without bg source")
	}
	if err := validateCli(&cliOpts{bgGradient: true, sourceName: "bg"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseArgsGradientFromConfig(t *testing.T) {
	opts, err := parseArgs([]string{}, map[string]string{
		"gradient":         "true",
		"gradient_leds":    "120",
		"gradient_sample":  "row",
		"gradient_row":     "33",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.bgGradient {
		t.Fatal("expected bgGradient from config")
	}
	if opts.gradientLEDs != 120 {
		t.Fatalf("gradientLEDs: got %d want 120", opts.gradientLEDs)
	}
	if opts.gradientSample != "row" {
		t.Fatalf("gradientSample: got %q want row", opts.gradientSample)
	}
	if opts.gradientRow != 33 {
		t.Fatalf("gradientRow: got %d want 33", opts.gradientRow)
	}
}

func TestValidateCliGradientSampleAndRow(t *testing.T) {
	if err := validateCli(&cliOpts{gradientSample: "bogus"}); err == nil {
		t.Fatal("expected error for bad gradient-sample")
	}
	if err := validateCli(&cliOpts{gradientSample: "average", gradientRow: 101}); err == nil {
		t.Fatal("expected error for gradient-row > 100")
	}
}
