// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"bytes"
	"errors"
	"image"
	"math"
	"sync"
	"testing"
	"time"
)

// TestSessionShowsAndSends: against the demo, a session says Connected,
// shows pictures, and a wheel turn changes the picture.
func TestSessionShowsAndSends(t *testing.T) {
	var mu sync.Mutex
	var pictures []*image.RGBA
	var said []string
	s := Session{
		Open: func() (Device, uint8, uint8, error) { return NewDemo(), DemoIn, DemoOut, nil },
		Show: func(img *image.RGBA) { mu.Lock(); pictures = append(pictures, img); mu.Unlock() },
		Say:  func(screen, _ string, _ bool) { mu.Lock(); said = append(said, screen); mu.Unlock() },
		Advice: func(err error) (string, string, bool) {
			t.Errorf("advice for %v", err)
			return "", "", false
		},
	}
	events, stop, done := make(chan Event, 8), make(chan struct{}), make(chan struct{})
	go func() { s.Run(events, stop); close(done) }()
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(pictures) }
	waitFor := func(n int) {
		for until := time.Now().Add(3 * time.Second); count() < n; {
			if time.Now().After(until) {
				t.Fatalf("%d pictures, want %d", count(), n)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitFor(1)
	mu.Lock()
	first := pictures[0]
	mu.Unlock()
	events <- Event{Steps: 3 * WheelStep}
	time.Sleep(200 * time.Millisecond)
	waitFor(2)
	mu.Lock()
	last := pictures[len(pictures)-1]
	mu.Unlock()
	if string(first.Pix) == string(last.Pix) {
		t.Fatal("the picture didn't change after the wheel turned")
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the session didn't stop")
	}
	if len(said) == 0 || said[0] != "Connected" {
		t.Fatalf("said %q", said)
	}
}

// TestSessionAdvisesAndRetries: a failed open is said with the advice, and
// tried again.
func TestSessionAdvisesAndRetries(t *testing.T) {
	opens := make(chan struct{}, 8)
	s := Session{
		Open: func() (Device, uint8, uint8, error) {
			opens <- struct{}{}
			return nil, 0, 0, errors.New("no iPod")
		},
		Show:   func(*image.RGBA) {},
		Say:    func(string, string, bool) {},
		Advice: func(err error) (string, string, bool) { return "No iPod connected", err.Error(), false },
	}
	stop := make(chan struct{})
	go s.Run(make(chan Event), stop)
	defer close(stop)
	for range 2 {
		select {
		case <-opens:
		case <-time.After(3 * time.Second):
			t.Fatal("not tried again")
		}
	}
}

func TestGesture(t *testing.T) {
	var got []Event
	send := func(e Event) { got = append(got, e) }
	var g Gesture

	// The centre button: down, up.
	g.Begin(WheelX, WheelY, send)
	if g.Pressed != "select" {
		t.Fatalf("pressed %q", g.Pressed)
	}
	g.End(send)
	if len(got) != 2 || got[0] != (Event{Button: "select", Down: true}) || got[1] != (Event{Button: "select"}) {
		t.Fatalf("centre: %+v", got)
	}

	// A click on the ring's top: Menu, down and up at the end.
	got = nil
	r := (WheelRadius + CenterRadius) / 2
	g.Begin(WheelX, WheelY-r, send)
	if g.Pressed != "menu" || len(got) != 0 {
		t.Fatalf("ring press: %q %+v", g.Pressed, got)
	}
	g.End(send)
	if len(got) != 2 || got[0] != (Event{Button: "menu", Down: true}) || got[1] != (Event{Button: "menu"}) {
		t.Fatalf("ring click: %+v", got)
	}

	// A whole turn clockwise from the right: WheelStepsPerTurn steps, no
	// button.
	got = nil
	g.Begin(WheelX+r, WheelY, send)
	for i := 1; i <= 64; i++ {
		a := 2 * math.Pi * float64(i) / 64
		g.Move(WheelX+r*math.Cos(a), WheelY+r*math.Sin(a), send)
	}
	g.End(send)
	steps := 0
	for _, e := range got {
		if e.Button != "" {
			t.Fatalf("a turn sent a button: %+v", got)
		}
		steps += e.Steps
	}
	if steps < WheelStepsPerTurn-1 || steps > WheelStepsPerTurn {
		t.Fatalf("a turn: %d steps", steps)
	}

	// The body: nothing.
	got = nil
	g.Begin(1, 1, send)
	g.Move(2, 2, send)
	g.End(send)
	if len(got) != 0 {
		t.Fatalf("body: %+v", got)
	}
}

func TestScroll(t *testing.T) {
	var s Scroll
	if n := s.Add(1, false); n != WheelStep {
		t.Fatalf("a notch: %d", n)
	}
	total := 0
	for range 10 {
		total += s.Add(1.6, true) // 16 pixels: a row
	}
	if total != WheelStep {
		t.Fatalf("16 touchpad pixels: %d steps", total)
	}
	if n := s.Add(-1, false); n != -WheelStep {
		t.Fatalf("back a notch: %d", n)
	}
}

// TestDemoScreen: a screen grab in place of the demo's list; anything else
// leaves the list.
func TestDemoScreen(t *testing.T) {
	list := NewDemo().picture()
	t.Setenv(DemoScreen, "../../docs/screenshots/album-year.png")
	grab := NewDemo().picture()
	if len(grab) != len(list) || bytes.Equal(grab, list) {
		t.Errorf("the grab: %d bytes, the list %d, same %v", len(grab), len(list), bytes.Equal(grab, list))
	}
	for _, other := range []string{"../../docs/screenshots/format-badge.png", "nothing.png", "demo.go"} {
		t.Setenv(DemoScreen, other)
		if !bytes.Equal(NewDemo().picture(), list) {
			t.Errorf("%s: not the list", other)
		}
	}
}
