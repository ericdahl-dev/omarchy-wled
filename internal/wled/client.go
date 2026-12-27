// Package wled talks to a WLED device over its JSON API (solid color, per-LED strip, LED count).
package wled

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	requestTimeout = 5 * time.Second
	// maxLEDsPerPost is a WLED firmware limit; longer strips are sent in parts.
	maxLEDsPerPost = 256
)

// Device is one WLED device.
type Device struct {
	Address  string // host or IP, with an optional port
	ledCount int    // 0 until WLED has been asked
}

// PostSolid sends one color for all LEDs; clears gradient freeze (fx=Solid, frz=false).
func (d *Device) PostSolid(rgb [3]uint8, brightness int) error {
	return d.postState(brightness, map[string]any{
		"fx":  0,
		"frz": false,
		"col": [][]int{{int(rgb[0]), int(rgb[1]), int(rgb[2])}},
	})
}

// PostStrip sends one color per LED via seg[].i. An error can leave the strip partly updated.
func (d *Device) PostStrip(strip [][3]uint8, brightness int) error {
	if len(strip) == 0 {
		return fmt.Errorf("no strip colors")
	}
	for offset := 0; offset < len(strip); offset += maxLEDsPerPost {
		// seg.i: optional LED start offset, then one RRGGBB hex string per LED.
		var leds []any
		if offset > 0 {
			leds = append(leds, offset)
		}
		for _, c := range strip[offset:min(offset+maxLEDsPerPost, len(strip))] {
			leds = append(leds, fmt.Sprintf("%02X%02X%02X", c[0], c[1], c[2]))
		}
		if err := d.postState(brightness, map[string]any{"i": leds}); err != nil {
			return err
		}
	}
	return nil
}

// LEDCount asks WLED for its strip length the first time, then returns the same answer.
func (d *Device) LEDCount() (int, error) {
	if d.ledCount > 0 {
		return d.ledCount, nil
	}
	var info struct {
		Leds struct {
			Count int `json:"count"`
		} `json:"leds"`
	}
	if err := d.request(http.MethodGet, "info", nil, &info); err != nil {
		return 0, err
	}
	if info.Leds.Count <= 0 {
		return 0, fmt.Errorf("WLED reported invalid LED count")
	}
	d.ledCount = info.Leds.Count
	return d.ledCount, nil
}

func (d *Device) postState(brightness int, segment map[string]any) error {
	payload, err := json.Marshal(map[string]any{
		"on":  true,
		"bri": max(0, min(255, brightness)),
		"seg": []map[string]any{segment},
	})
	if err != nil {
		return err
	}
	return d.request(http.MethodPost, "state", bytes.NewReader(payload), nil)
}

// request calls /json/<name> and decodes the reply into out unless it is nil.
func (d *Device) request(method, name string, body io.Reader, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+d.Address+"/json/"+name, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusMultiStatus {
		return fmt.Errorf("WLED /json/%s returned HTTP %d", name, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
