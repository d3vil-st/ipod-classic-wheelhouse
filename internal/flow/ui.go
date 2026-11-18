// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// UI is what a flow tells its front end: the text CLI (TextUI) or a GUI.
// Calls come from the goroutine running the flow; a GUI hands them over
// to its main loop. The flow never asks the UI for input: what the user
// does with the iPod (enter DFU, reconnect) is observed over USB, and a
// confirmation is the front end's job before it starts the flow.
type UI interface {
	// Step announces step n of total (total 0: unnumbered).
	Step(n, total int, title string)
	// Info is a line of narration.
	Info(text string)
	// Instruct asks the user to do something with the iPod now; the flow
	// is waiting on USB for the result. Shown until the next Step or
	// Instruct.
	Instruct(text string)
	// Progress reports work in [0, 1] under a label ("Decrypting the
	// firmware on the iPod", "Flashing"). A new label starts a new bar.
	Progress(label string, fraction float64)
	// Detected reports the identified iPod.
	Detected(info device.DeviceInfo)
}

// LogUI is a UI with a log apart from the step's status (the GUIs' log
// pane): Log writes a line there only, leaving the status as it is.
type LogUI interface {
	Log(text string)
}

// logOnly writes text to ui's log, or narrates it where the UI has no
// separate log (a terminal, where the narration is the log).
func logOnly(ui UI, text string) {
	if l, ok := ui.(LogUI); ok {
		l.Log(text)
		return
	}
	ui.Info(text)
}

// TextUI writes the flow to a terminal, as the CLI has always printed it.
type TextUI struct {
	w        io.Writer
	label    string // current progress label; "" when no bar is open
	start    time.Time
	lastTick int
}

// NewTextUI returns a UI that prints to w.
func NewTextUI(w io.Writer) *TextUI { return &TextUI{w: w} }

// endBar terminates an open \r progress line before other output.
func (t *TextUI) endBar() {
	if t.label != "" {
		fmt.Fprintln(t.w)
		t.label = ""
	}
}

func (t *TextUI) Step(n, total int, title string) {
	t.endBar()
	if total > 0 {
		fmt.Fprintf(t.w, "==> %d. %s\n", n, title)
	} else {
		fmt.Fprintf(t.w, "==> %s\n", title)
	}
}

func (t *TextUI) Info(text string) {
	t.endBar()
	for _, line := range strings.Split(text, "\n") {
		fmt.Fprintln(t.w, "    "+line)
	}
}

func (t *TextUI) Instruct(text string) {
	t.endBar()
	for _, line := range strings.Split(text, "\n") {
		fmt.Fprintln(t.w, "  > "+line)
	}
}

func (t *TextUI) Progress(label string, fraction float64) {
	if label != t.label {
		t.endBar()
		t.label, t.start, t.lastTick = label, timeNow(), -1
	}
	tick := int(fraction * 1000) // 0.1% steps
	if tick == t.lastTick {
		return
	}
	t.lastTick = tick
	elapsed := timeSince(t.start).Seconds()
	eta := ""
	if fraction > 0.01 && fraction < 1 {
		eta = fmt.Sprintf("  eta ~%ds", int(elapsed*(1/fraction-1)+0.5))
	}
	fmt.Fprintf(t.w, "\r    %s %5.1f%%  elapsed %4ds%s      ", label, float64(tick)/10, int(elapsed), eta)
}

func (t *TextUI) Detected(info device.DeviceInfo) {
	t.Info(DescribeIPod(info))
}

// DescribeIPod is the iPod in a line for people: "iPod: iPod classic
// (2007), Apple's firmware 1.1.2". DeviceInfo.String has the rest.
func DescribeIPod(info device.DeviceInfo) string {
	model := info.Model
	if model == "" {
		model = "unknown model"
	}
	s := "iPod: " + model
	if info.Firmware != "" {
		s += ", Apple's firmware " + info.Firmware
	}
	return s
}

// Close terminates an open progress line (call when the flow returns).
func (t *TextUI) Close() { t.endBar() }
