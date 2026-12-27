package push_test

import (
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ericdahl-dev/omarchy-wled/internal/push"
	"github.com/ericdahl-dev/omarchy-wled/internal/source"
	"github.com/ericdahl-dev/omarchy-wled/internal/wallpaper"
	"github.com/ericdahl-dev/omarchy-wled/internal/wledtest"
)

type fixedColor [3]uint8

func (c fixedColor) Read() ([3]uint8, error)   { return c, nil }
func (c fixedColor) WatchPaths() []string      { return nil }
func (c fixedColor) Sentinel() (string, error) { return "", nil }
func (c fixedColor) ReadStrip(int) ([][3]uint8, error) {
	return nil, errors.New("one color only")
}

// ramp is a gradient source: LED i has red = i.
type ramp struct{ fixedColor }

func (ramp) ReadStrip(leds int) ([][3]uint8, error) {
	strip := make([][3]uint8, leds)
	for i := range strip {
		strip[i][0] = uint8(i)
	}
	return strip, nil
}

// redBlueWallpaper makes the current wallpaper red on the left and blue on the right.
func redBlueWallpaper(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 1))
	for x := range 4 {
		c := color.RGBA{R: 255, A: 255}
		if x >= 2 {
			c = color.RGBA{B: 255, A: 255}
		}
		img.Set(x, 0, c)
	}
	path := filepath.Join(t.TempDir(), "bg.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	wallpaper.AlternateSymlinkPath = path
	t.Cleanup(func() { wallpaper.AlternateSymlinkPath = "" })
	return path
}

func mustPush(t *testing.T, p *push.Pusher, src source.Source, set push.Settings, wantSent bool) push.Result {
	t.Helper()
	res, err := p.Push(src, set)
	if err != nil {
		t.Fatal(err)
	}
	if res.Sent != wantSent {
		t.Fatalf("Sent = %v, want %v (%+v)", res.Sent, wantSent, set)
	}
	return res
}

func TestPush_SendsOnlyWhatChanged(t *testing.T) {
	a, b := wledtest.Start(t, 0), wledtest.Start(t, 0)
	set := push.Settings{Address: a.Address, Brightness: 255, Saturation: 1}
	red, blue := fixedColor{200, 0, 0}, fixedColor{0, 0, 200}
	var p push.Pusher

	mustPush(t, &p, red, set, true)
	mustPush(t, &p, red, set, false)
	mustPush(t, &p, blue, set, true)
	set.Brightness = 40
	mustPush(t, &p, blue, set, true)
	mustPush(t, &p, blue, set, false)
	posts := a.Received()
	if len(posts) != 3 || posts[2].Brightness != 40 {
		t.Errorf("first device got %+v", posts)
	}

	set.Address = b.Address
	mustPush(t, &p, blue, set, true)
	if n := len(b.Received()); n != 1 {
		t.Errorf("second device got %d POSTs, want 1", n)
	}
}

func TestPush_AppliesSaturation(t *testing.T) {
	srv := wledtest.Start(t, 0)
	res := mustPush(t, &push.Pusher{}, fixedColor{100, 200, 150}, push.Settings{Address: srv.Address, Brightness: 255}, true)
	if res.Colors[0] != [3]uint8{200, 200, 200} {
		t.Errorf("saturation 0 should give gray, got %v", res.Colors[0])
	}
}

func TestPush_Gradient(t *testing.T) {
	redBlueWallpaper(t)
	srv := wledtest.Start(t, 6)
	set := push.Settings{Address: srv.Address, Brightness: 255, Saturation: 1, Gradient: true, GradientLEDs: 4}
	var p push.Pusher

	res := mustPush(t, &p, &source.Wallpaper{}, set, true)
	if !res.Gradient || len(res.Colors) != 4 || res.Colors[0] != [3]uint8{255, 0, 0} || res.Colors[3] != [3]uint8{0, 0, 255} {
		t.Errorf("got %+v", res)
	}
	mustPush(t, &p, &source.Wallpaper{}, set, false)

	set.GradientLEDs = 0
	if res := mustPush(t, &p, &source.Wallpaper{}, set, true); len(res.Colors) != 6 {
		t.Errorf("should use the device's LED count, got %d colors", len(res.Colors))
	}
	set.Gradient = false
	mustPush(t, &p, &source.Wallpaper{}, set, true)
}

func TestPush_GradientFromAnySource(t *testing.T) {
	srv := wledtest.Start(t, 3)
	set := push.Settings{Address: srv.Address, Brightness: 255, Saturation: 1, Gradient: true}
	res := mustPush(t, &push.Pusher{}, ramp{}, set, true)
	if want := [][3]uint8{{0}, {1}, {2}}; !slices.Equal(res.Colors, want) {
		t.Errorf("got %v, want %v", res.Colors, want)
	}
	if posts := srv.Received(); len(posts) != 1 || posts[0].Segment["i"] == nil {
		t.Errorf("want one strip, got %+v", posts)
	}
}

func TestPush_GradientErrors(t *testing.T) {
	path := redBlueWallpaper(t)
	srv := wledtest.Start(t, 0)
	set := push.Settings{Address: srv.Address, Brightness: 255, Saturation: 1, Gradient: true, GradientLEDs: 4}
	if _, err := (&push.Pusher{}).Push(fixedColor{}, set); err == nil {
		t.Error("expected an error for a gradient without the wallpaper source")
	}
	if err := os.WriteFile(path, []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (&push.Pusher{}).Push(&source.Wallpaper{}, set); err == nil {
		t.Error("expected an error for an unreadable wallpaper")
	}
	if n := len(srv.Received()); n != 0 {
		t.Errorf("nothing should be sent, got %d POSTs", n)
	}
}

func TestPush_FailedSendIsSentAgain(t *testing.T) {
	redBlueWallpaper(t)
	srv := wledtest.Start(t, 0, 200, 500, 200, 500)
	solid := push.Settings{Address: srv.Address, Brightness: 255, Saturation: 1}
	strip := solid
	strip.Gradient, strip.GradientLEDs = true, 2
	wall := &source.Wallpaper{}
	old := fixedColor{9, 9, 9}
	var p push.Pusher

	mustPush(t, &p, old, solid, true)
	res, err := p.Push(fixedColor{1, 2, 3}, solid)
	if err == nil || res.Sent {
		t.Fatalf("expected a failed send, got %+v, %v", res, err)
	}
	if len(res.Colors) != 1 || res.Colors[0] != [3]uint8{1, 2, 3} {
		t.Errorf("colors should be known after a failed send, got %v", res.Colors)
	}
	// The device may show anything now, so even the last good color goes out again.
	mustPush(t, &p, old, solid, true)
	if _, err := p.Push(wall, strip); err == nil {
		t.Fatal("expected a failed strip")
	}
	mustPush(t, &p, wall, strip, true)
}
