// SPDX-License-Identifier: GPL-3.0-or-later

// Package helper runs wheelhouse's privileged part apart from its GUI, so
// the GUI never runs as root and nothing on the system has to change:
//
//   - the standalone binary: `pkexec wheelhouse helper`, started once per
//     GUI session (one administrator-password prompt), talking over its
//     stdin and stdout; it exits when the GUI closes them;
//   - the snap: `wheelhouse serve`, the snap's socket-activated root
//     service, which asks polkit whether the connecting user may manage
//     the iPod (the same password prompt) before serving them.
//
// The protocol is newline-delimited JSON both ways. The server first sends
//
//	{"event":"ready","version":1}
//
// (or an error event, and closes). Then, per request
//
//	{"cmd":"info"}                               SysInfo, the iPod stays mounted
//	{"cmd":"detect"}                             wait for disk mode, read the model
//	{"cmd":"install","fw":"2.0.4","profile":"full","guid":"000A27..."}
//	{"cmd":"restore","fw":""}
//	{"cmd":"update","fw":"2.0.4","profile":"bt+formats","freebooted":false}
//	{"cmd":"abort"}  stops the running request where it writes nothing to
//	                 the iPod (flow.Abort); taken at once, answered only
//	                 by an info event when refused
//
// it answers with flow.JSONUI's events, closed by done or error (which
// says whether anything was written to the iPod: flow.Written). Requests
// run one at a time; the server only runs these, with checked arguments.
package helper

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// Version is the protocol version in the ready event. 2: the confirm
// event and its answer (the erase of the music partition).
const Version = 2

// Request is one thing for the helper to do.
type Request struct {
	Cmd        string `json:"cmd"`
	Firmware   string `json:"fw,omitempty"`
	Profile    string `json:"profile,omitempty"`
	Freebooted bool   `json:"freebooted,omitempty"` // update: the user says the iPod has the patch
	// install: the FireWire GUID of the iPod the GUI read, with fw chosen
	// for it (flow.Options.IPodGUID): no second read of the model.
	GUID string `json:"guid,omitempty"`
	// answer (to a confirm event, while a request runs): erase the music
	// partition or not, and the filesystem chosen for it.
	Erase  bool   `json:"erase,omitempty"`
	Format string `json:"format,omitempty"`
}

// Ops is what the helper runs: the real flows (DefaultOps), or fakes in
// tests.
type Ops struct {
	Info    func() (device.DeviceInfo, error)
	Detect  func(flow.UI) (device.DeviceInfo, error)
	Install func(ui flow.UI, fw, profile, guid string) error
	Restore func(ui flow.UI, fw string) error
	Update  func(ui flow.UI, fw, profile string, freebooted bool) error
	// Partition checks the music partition on its own (flow.CheckPartition).
	Partition func(ui flow.UI) error
	// After runs after every request.
	After func()
	// Abort asks the running request to stop (flow.Abort).
	Abort func() error
}

// errVideoRestore refuses a front end's request to restore an iPod with
// video: that restore writes a disk partition and is command-line only.
var errVideoRestore = errors.New("restoring an iPod with video's firmware 1.3 is command-line " +
	"only for now: sudo wheelhouse restore --fw 1.3 --dry-run")

// DefaultOps runs the real flows, and afterwards hands what they put in
// the user's cache back to the user (the helper runs as root for them).
func DefaultOps() Ops {
	return Ops{
		Info: func() (device.DeviceInfo, error) {
			info, _, err := flow.ReadIPodInfo()
			return info, err
		},
		Detect: flow.DetectIPod,
		Install: func(ui flow.UI, fw, profile, guid string) error {
			return flow.Run(ui, flow.Options{Firmware: fw, Profile: profile, IPodGUID: guid})
		},
		Restore: func(ui flow.UI, fw string) error {
			if fw == device.VideoFirmware {
				// The 5.5G's restore is command-line only.
				return errVideoRestore
			}
			return flow.Restore(ui, flow.RestoreOptions{Firmware: fw})
		},
		Update: func(ui flow.UI, fw, profile string, freebooted bool) error {
			return flow.Update(ui, flow.UpdateOptions{Firmware: fw, Profile: profile, Freebooted: freebooted})
		},
		Partition: func(ui flow.UI) error {
			return flow.CheckPartition(ui, flow.PartitionOptions{})
		},
		After: platform.GiveCacheToInvoker,
		Abort: flow.Abort,
	}
}

type event struct {
	Event    string           `json:"event"`
	Version  int              `json:"version,omitempty"`
	N        int              `json:"n,omitempty"`
	Total    int              `json:"total,omitempty"`
	Title    string           `json:"title,omitempty"`
	Text     string           `json:"text,omitempty"`
	Label    string           `json:"label,omitempty"`
	Fraction float64          `json:"fraction,omitempty"`
	IPod     *flow.DeviceJSON `json:"ipod,omitempty"`
	Message  string           `json:"message,omitempty"`
	Aborted  bool             `json:"aborted,omitempty"`
	Written  *bool            `json:"written,omitempty"` // error: nil from a helper that doesn't say
	Note     string           `json:"note,omitempty"`
	Value    bool             `json:"value,omitempty"`   // abortable
	Kind     string           `json:"kind,omitempty"`    // confirm
	Choices  []string         `json:"choices,omitempty"` // confirm
}

// sendReady and sendRefusal open a session.
func sendReady(w io.Writer) error {
	return json.NewEncoder(w).Encode(event{Event: "ready", Version: Version})
}

func sendRefusal(w io.Writer, err error) error {
	return json.NewEncoder(w).Encode(event{Event: "error", Message: err.Error()})
}

var (
	profileName = regexp.MustCompile(`^[a-z0-9][a-z0-9+_-]{0,159}$`)
	guidValue   = regexp.MustCompile(`^(0[xX])?[0-9A-Fa-f]{1,32}$`)
)

func (r Request) check() error {
	if !slices.Contains([]string{"info", "detect", "install", "restore", "update", "partition"}, r.Cmd) {
		return fmt.Errorf("unknown request %q", r.Cmd)
	}
	if r.Firmware != "" && !slices.Contains(device.SupportedFirmwares, r.Firmware) {
		return fmt.Errorf("unsupported firmware %q", r.Firmware)
	}
	if r.Profile != "" && !profileName.MatchString(r.Profile) {
		return fmt.Errorf("bad profile name %q", r.Profile)
	}
	if r.GUID != "" && (r.Cmd != "install" || !guidValue.MatchString(r.GUID)) {
		return fmt.Errorf("bad iPod GUID %q", r.GUID)
	}
	return nil
}

// serve runs requests from r until it closes, under mu (one at a time
// across connections: they share the iPod). An "abort" is taken as soon
// as it arrives, while a request runs.
func serve(r io.Reader, w io.Writer, ops Ops, mu *sync.Mutex) error {
	ui := flow.NewJSONUI(w)
	type item struct {
		req Request
		err error
	}
	items := make(chan item)
	readErr := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 64<<10)
		for sc.Scan() {
			var req Request
			err := json.Unmarshal(sc.Bytes(), &req)
			if err == nil && req.Cmd == "abort" {
				if ops.Abort != nil {
					if aerr := ops.Abort(); aerr != nil {
						ui.Info(aerr.Error())
					}
				}
				continue
			}
			if err == nil && req.Cmd == "answer" {
				ui.Answer(req.Erase, req.Format)
				continue
			}
			items <- item{req, err}
		}
		ui.NoAnswers() // the GUI is gone
		close(items)
		readErr <- sc.Err()
	}()
	for it := range items {
		err := it.err
		if err == nil {
			err = it.req.check()
		}
		if err == nil {
			mu.Lock()
			err = run(ui, it.req, ops)
			if ops.After != nil {
				ops.After()
			}
			mu.Unlock()
		}
		ui.Finish(err)
	}
	return <-readErr
}

func run(ui flow.UI, req Request, ops Ops) error {
	switch req.Cmd {
	case "info":
		info, err := ops.Info()
		if err == nil {
			ui.Detected(info)
		}
		return err
	case "detect":
		_, err := ops.Detect(ui)
		return err
	case "install":
		return ops.Install(ui, req.Firmware, req.Profile, req.GUID)
	case "restore":
		return ops.Restore(ui, req.Firmware)
	case "update":
		return ops.Update(ui, req.Firmware, req.Profile, req.Freebooted)
	case "partition":
		if ops.Partition == nil {
			return fmt.Errorf("this helper can't check the music partition")
		}
		return ops.Partition(ui)
	}
	return fmt.Errorf("unknown request %q", req.Cmd) // check() refuses these first
}

// ServeStdio is `wheelhouse helper`: a session over stdin and stdout, for
// the GUI that started it through pkexec. It returns when stdin closes
// (the GUI quit), after the request in progress: a flash is never cut
// short.
func ServeStdio(r io.Reader, w io.Writer, ops Ops) error {
	if err := sendReady(w); err != nil {
		return err
	}
	return serve(r, w, ops, &sync.Mutex{})
}

// Client is the GUI's end of a session.
type Client struct {
	mu     sync.Mutex // one request at a time
	wmu    sync.Mutex // writes: a request, or an abort while one runs
	w      io.Writer
	sc     *bufio.Scanner
	close  func() error
	broken error
}

// ErrGone means the helper stopped (it crashed, or was killed).
var ErrGone = errors.New("wheelhouse's privileged helper stopped")

// NewClient opens a session over r and w: it waits for the ready event
// (while the user answers the password prompt). closer ends the session.
func NewClient(r io.Reader, w io.Writer, closer func() error) (*Client, error) {
	c := &Client{w: w, sc: bufio.NewScanner(r), close: closer}
	c.sc.Buffer(make([]byte, 64<<10), 1<<20)
	if !c.sc.Scan() {
		if err := c.sc.Err(); err != nil {
			return nil, err
		}
		return nil, ErrGone
	}
	var e event
	if err := json.Unmarshal(c.sc.Bytes(), &e); err != nil {
		return nil, fmt.Errorf("helper: %w", err)
	}
	switch {
	case e.Event == "error":
		return nil, errors.New(e.Message)
	case e.Event != "ready":
		return nil, fmt.Errorf("helper: unexpected %q before ready", e.Event)
	case e.Version != Version:
		return nil, fmt.Errorf("helper speaks protocol %d, this app %d", e.Version, Version)
	}
	return c, nil
}

// Close ends the session: the helper exits (or the connection closes).
func (c *Client) Close() error {
	if c.close == nil {
		return nil
	}
	return c.close()
}

// do sends req and plays its events onto ui (nil: discarded); it returns
// the last iPod reported.
func (c *Client) do(req Request, ui flow.UI) (*device.DeviceInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken != nil {
		return nil, c.broken
	}
	if ui == nil {
		ui = discard{}
	}
	c.wmu.Lock()
	err := json.NewEncoder(c.w).Encode(req)
	c.wmu.Unlock()
	if err != nil {
		c.broken = fmt.Errorf("%w: %v", ErrGone, err)
		return nil, c.broken
	}
	var last *device.DeviceInfo
	for c.sc.Scan() {
		var e event
		if err := json.Unmarshal(c.sc.Bytes(), &e); err != nil {
			continue
		}
		switch e.Event {
		case "step":
			ui.Step(e.N, e.Total, e.Title)
		case "info":
			ui.Info(e.Text)
		case "log":
			if l, ok := ui.(flow.LogUI); ok {
				l.Log(e.Text)
			}
		case "instruct":
			ui.Instruct(e.Text)
		case "progress":
			ui.Progress(e.Label, e.Fraction)
		case "abortable":
			if a, ok := ui.(flow.AbortableUI); ok {
				a.Abortable(e.Value)
			}
		case "confirm":
			// The flow waits for this answer; a UI that can't ask says no.
			ans := Request{Cmd: "answer"}
			if p, ok := ui.(flow.ErasePrompter); ok && (e.Kind == flow.AskErase || e.Kind == flow.AskFormat || e.Kind == flow.AskFixTable) {
				req := flow.EraseRequest{Kind: e.Kind, Text: e.Text}
				for _, c := range e.Choices {
					req.Choices = append(req.Choices, diskfmt.FS(c))
				}
				erase, fs := p.ConfirmErase(req)
				ans.Erase, ans.Format = erase, string(fs)
			}
			c.wmu.Lock()
			err := json.NewEncoder(c.w).Encode(ans)
			c.wmu.Unlock()
			if err != nil {
				c.broken = fmt.Errorf("%w: %v", ErrGone, err)
				return nil, c.broken
			}
		case "detected":
			if e.IPod != nil {
				info := flow.DeviceFromJSON(*e.IPod)
				last = &info
				ui.Detected(info)
			}
		case "done":
			return last, nil
		case "error":
			err := errors.New(e.Message)
			if e.Aborted {
				err = fmt.Errorf("%w: %s", flow.ErrAborted,
					strings.TrimPrefix(e.Message, flow.ErrAborted.Error()+": "))
			}
			if e.Written != nil {
				err = flow.WithOutcome(err, *e.Written, e.Note)
			}
			return last, err
		}
	}
	c.broken = ErrGone
	if err := c.sc.Err(); err != nil {
		c.broken = fmt.Errorf("%w: %v", ErrGone, err)
	}
	return nil, c.broken
}

func (c *Client) identity(cmd string, ui flow.UI) (device.DeviceInfo, error) {
	info, err := c.do(Request{Cmd: cmd}, ui)
	if err != nil {
		return device.DeviceInfo{}, err
	}
	if info == nil {
		return device.DeviceInfo{}, errors.New("helper: no iPod reported")
	}
	return *info, nil
}

// Info reads the iPod's SysInfo (it stays mounted).
func (c *Client) Info() (device.DeviceInfo, error) { return c.identity("info", nil) }

// Detect waits for the iPod in disk mode and reads its model.
func (c *Client) Detect(ui flow.UI) (device.DeviceInfo, error) { return c.identity("detect", ui) }

// Install runs the install flow (flow.Run); guid: the iPod the GUI read
// (flow.Options.IPodGUID), "" for none.
func (c *Client) Install(ui flow.UI, fw, profile, guid string) error {
	_, err := c.do(Request{Cmd: "install", Firmware: fw, Profile: profile, GUID: guid}, ui)
	return err
}

// Abort asks the running request to stop where it writes nothing to the
// iPod; while it writes, the helper says so in an info event and carries on.
func (c *Client) Abort() error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return json.NewEncoder(c.w).Encode(Request{Cmd: "abort"})
}

// Update runs the update flow (flow.Update).
func (c *Client) Update(ui flow.UI, fw, profile string, freebooted bool) error {
	_, err := c.do(Request{Cmd: "update", Firmware: fw, Profile: profile, Freebooted: freebooted}, ui)
	return err
}

// Restore runs the restore flow (flow.Restore).
func (c *Client) Restore(ui flow.UI, fw string) error {
	_, err := c.do(Request{Cmd: "restore", Firmware: fw}, ui)
	return err
}

// Partition checks the iPod's music partition (flow.CheckPartition).
func (c *Client) Partition(ui flow.UI) error {
	_, err := c.do(Request{Cmd: "partition"}, ui)
	return err
}

type discard struct{}

func (discard) Step(int, int, string)      {}
func (discard) Info(string)                {}
func (discard) Instruct(string)            {}
func (discard) Progress(string, float64)   {}
func (discard) Detected(device.DeviceInfo) {}
