// Package wledtest is a fake WLED device for tests.
package wledtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Post is one state change the fake received.
type Post struct {
	Status     int // what it answered
	On         bool
	Brightness int
	Segment    map[string]any
}

// Server answers like WLED and reports every POST on Posts.
type Server struct {
	Address string
	Posts   chan Post
}

// Start runs a device with ledCount LEDs. It answers POSTs with replies in order, then with 200.
func Start(t *testing.T, ledCount int, replies ...int) *Server {
	t.Helper()
	s := &Server{Posts: make(chan Post, 100)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /json/info", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"leds":{"count":%d}}`, ledCount)
	})
	mux.HandleFunc("POST /json/state", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			On  bool             `json:"on"`
			Bri int              `json:"bri"`
			Seg []map[string]any `json:"seg"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Seg) != 1 {
			t.Errorf("bad state body: %+v (%v)", body, err)
			return
		}
		status := http.StatusOK
		if len(replies) > 0 {
			status, replies = replies[0], replies[1:]
		}
		w.WriteHeader(status)
		s.Posts <- Post{Status: status, On: body.On, Brightness: body.Bri, Segment: body.Seg[0]}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.Address = strings.TrimPrefix(srv.URL, "http://")
	return s
}

// Received returns the POSTs so far and forgets them.
func (s *Server) Received() []Post {
	var posts []Post
	for {
		select {
		case p := <-s.Posts:
			posts = append(posts, p)
		default:
			return posts
		}
	}
}

// WantStatuses waits for POSTs answered with exactly these statuses, and no more.
func (s *Server) WantStatuses(t *testing.T, want ...int) {
	t.Helper()
	for i, status := range want {
		select {
		case got := <-s.Posts:
			if got.Status != status {
				t.Fatalf("POST %d: got %d, want %d", i+1, got.Status, status)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("POST %d never came", i+1)
		}
	}
	select {
	case got := <-s.Posts:
		t.Fatalf("unexpected extra POST %+v", got)
	case <-time.After(300 * time.Millisecond):
	}
}

// SolidHex returns the color of a solid push as rrggbb, or "" for anything else.
func SolidHex(p Post) string {
	cols, _ := p.Segment["col"].([]any)
	if len(cols) == 0 {
		return ""
	}
	rgb, _ := cols[0].([]any)
	if len(rgb) < 3 {
		return ""
	}
	return fmt.Sprintf("%02x%02x%02x", int(rgb[0].(float64)), int(rgb[1].(float64)), int(rgb[2].(float64)))
}
