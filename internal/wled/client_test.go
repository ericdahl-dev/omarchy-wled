package wled_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/ericdahl-dev/omarchy-wled/internal/wled"
	"github.com/ericdahl-dev/omarchy-wled/internal/wledtest"
)

func TestPostSolid_Payload(t *testing.T) {
	srv := wledtest.Start(t, 0)
	d := &wled.Device{Address: srv.Address}
	if err := d.PostSolid([3]uint8{130, 251, 156}, 200); err != nil {
		t.Fatal(err)
	}
	p := <-srv.Posts
	if !p.On || p.Brightness != 200 {
		t.Errorf("got on=%v bri=%d", p.On, p.Brightness)
	}
	if got := fmt.Sprint(p.Segment); got != "map[col:[[130 251 156]] frz:false fx:0]" {
		t.Errorf("segment: %s", got)
	}
}

func TestPostSolid_ErrorOnBadStatus(t *testing.T) {
	srv := wledtest.Start(t, 0, http.StatusInternalServerError)
	if err := (&wled.Device{Address: srv.Address}).PostSolid([3]uint8{1, 2, 3}, 255); err == nil {
		t.Fatal("expected an error for HTTP 500")
	}
}

func TestPostStrip_OneHexPerLED(t *testing.T) {
	srv := wledtest.Start(t, 0)
	d := &wled.Device{Address: srv.Address}
	if err := d.PostStrip([][3]uint8{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}}, 199); err != nil {
		t.Fatal(err)
	}
	p := <-srv.Posts
	if p.Brightness != 199 {
		t.Errorf("bri: got %d", p.Brightness)
	}
	if got := fmt.Sprint(p.Segment["i"]); got != "[FF0000 00FF00 0000FF]" {
		t.Errorf("seg.i: %s", got)
	}
}

func TestPostStrip_LongStripIsSentInParts(t *testing.T) {
	strip := make([][3]uint8, 600)
	strip[256] = [3]uint8{1, 2, 3}
	strip[599] = [3]uint8{4, 5, 6}

	srv := wledtest.Start(t, 0)
	if err := (&wled.Device{Address: srv.Address}).PostStrip(strip, 255); err != nil {
		t.Fatal(err)
	}
	posts := srv.Received()
	if len(posts) != 3 {
		t.Fatalf("want 3 POSTs, got %d", len(posts))
	}
	leds := func(i int) []any { return posts[i].Segment["i"].([]any) }
	if len(leds(0)) != 256 || len(leds(1)) != 257 || len(leds(2)) != 89 {
		t.Errorf("sizes: %d %d %d", len(leds(0)), len(leds(1)), len(leds(2)))
	}
	if leds(1)[0] != 256.0 || leds(1)[1] != "010203" || leds(2)[0] != 512.0 || leds(2)[88] != "040506" {
		t.Errorf("offsets or colors wrong: %v %v / %v %v", leds(1)[0], leds(1)[1], leds(2)[0], leds(2)[88])
	}

	srv = wledtest.Start(t, 0, 200, 500)
	if err := (&wled.Device{Address: srv.Address}).PostStrip(strip, 255); err == nil {
		t.Error("expected an error when the second part fails")
	}
	if n := len(srv.Received()); n != 2 {
		t.Errorf("should stop at the failed part, got %d POSTs", n)
	}
}

func TestLEDCount(t *testing.T) {
	d := &wled.Device{Address: wledtest.Start(t, 42).Address}
	if n, err := d.LEDCount(); err != nil || n != 42 {
		t.Fatalf("got %d, %v", n, err)
	}
	d.Address = "127.0.0.1:1" // a second request would fail
	if n, err := d.LEDCount(); err != nil || n != 42 {
		t.Errorf("answer should be remembered: got %d, %v", n, err)
	}
	if _, err := (&wled.Device{Address: wledtest.Start(t, 0).Address}).LEDCount(); err == nil {
		t.Error("expected an error for a count of 0")
	}
}
