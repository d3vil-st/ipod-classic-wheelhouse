// SPDX-License-Identifier: GPL-3.0-or-later

package helper

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
)

// TestDefaultRestoreRefusesIPodVideo: a front end can't start the 5.5G's
// partition restore through the helper (it is command-line only).
func TestDefaultRestoreRefusesIPodVideo(t *testing.T) {
	if err := DefaultOps().Restore(nil, device.VideoFirmware); !errors.Is(err, errVideoRestore) {
		t.Fatalf("got %v", err)
	}
}

// recorder is a flow.UI that remembers what it was told.
type recorder struct{ events []string }

func (r *recorder) Step(n, total int, title string) { r.events = append(r.events, "step:"+title) }
func (r *recorder) Info(text string)                { r.events = append(r.events, "info:"+text) }
func (r *recorder) Instruct(text string)            { r.events = append(r.events, "instruct:"+text) }
func (r *recorder) Progress(label string, f float64) {
	r.events = append(r.events, "progress:"+label)
}
func (r *recorder) Detected(info device.DeviceInfo) {
	r.events = append(r.events, "detected:"+info.SerialNumber)
}

var fakeIPod = device.DeviceInfo{SerialNumber: "SERIAL1", VisibleBuildID: "2.0.4", Firmware: "2.0.4",
	UpdaterFamilyID: 35, FamilyID: 11, VolumeFormat: "FAT32", DiskBytes: 160e9, RAMMB: 64}

func fakeOps(t *testing.T, afters *int) Ops {
	return Ops{
		Info: func() (device.DeviceInfo, error) { return fakeIPod, nil },
		Detect: func(ui flow.UI) (device.DeviceInfo, error) {
			ui.Info("waiting")
			ui.Detected(fakeIPod)
			return fakeIPod, nil
		},
		Install: func(ui flow.UI, fw, profile, guid string) error {
			if fw != "2.0.4" || profile != "full+demo" || guid != "000A270021414D71" {
				t.Errorf("install got fw=%q profile=%q guid=%q", fw, profile, guid)
			}
			ui.Step(1, 2, "one")
			ui.Instruct("do it")
			ui.Progress("Flashing", 0.5)
			return nil
		},
		Restore: func(ui flow.UI, fw string) error { return errors.New("restore broke") },
		Update: func(ui flow.UI, fw, profile string, freebooted bool) error {
			if fw != "1.1.2" || profile != "bt" || !freebooted {
				t.Errorf("update got fw=%q profile=%q freebooted=%v", fw, profile, freebooted)
			}
			ui.Step(3, 5, "Flash the custom firmware")
			return nil
		},
		After: func() { *afters++ },
	}
}

// session connects a Client to ServeStdio over pipes.
func session(t *testing.T, ops Ops) (*Client, chan error) {
	t.Helper()
	reqR, reqW := io.Pipe()
	evR, evW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := ServeStdio(reqR, evW, ops)
		evW.Close()
		done <- err
	}()
	c, err := NewClient(evR, reqW, reqW.Close)
	if err != nil {
		t.Fatal(err)
	}
	return c, done
}

func TestSessionRoundTrip(t *testing.T) {
	afters := 0
	c, done := session(t, fakeOps(t, &afters))

	info, err := c.Info()
	if err != nil || info.SerialNumber != "SERIAL1" || info.VolumeFormat != "FAT32" ||
		info.DiskBytes != 160e9 || info.UpdaterFamilyID != 35 {
		t.Fatalf("Info = %+v, %v", info, err)
	}

	rec := &recorder{}
	if info, err := c.Detect(rec); err != nil || info.SerialNumber != "SERIAL1" {
		t.Fatalf("Detect = %+v, %v", info, err)
	}
	if got := strings.Join(rec.events, ","); got != "info:waiting,detected:SERIAL1" {
		t.Fatalf("Detect events = %s", got)
	}

	rec = &recorder{}
	if err := c.Install(rec, "2.0.4", "full+demo", "000A270021414D71"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rec.events, ","); got != "step:one,instruct:do it,progress:Flashing" {
		t.Fatalf("Install events = %s", got)
	}

	if err := c.Restore(nil, ""); err == nil || err.Error() != "restore broke" || !flow.Written(err) ||
		flow.OutcomeNote(err) != flow.WrittenNote {
		t.Fatalf("Restore error = %v (written %v, note %q)", err, flow.Written(err), flow.OutcomeNote(err))
	}
	rec = &recorder{}
	if err := c.Update(rec, "1.1.2", "bt", true); err != nil || len(rec.events) != 1 {
		t.Fatalf("Update = %v, events %v", err, rec.events)
	}
	if afters != 5 {
		t.Fatalf("After ran %d times; want 5", afters)
	}

	// Closing the session ends the helper.
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRequestsAreChecked(t *testing.T) {
	afters := 0
	c, _ := session(t, fakeOps(t, &afters))
	defer c.Close()
	if err := c.Install(nil, "../../etc", "full", ""); err == nil || !strings.Contains(err.Error(), "unsupported firmware") {
		t.Fatalf("bad firmware: %v", err)
	}
	if err := c.Install(nil, "2.0.4", "--recipe=/tmp/x", ""); err == nil || !strings.Contains(err.Error(), "bad profile") {
		t.Fatalf("bad profile: %v", err)
	}
	if err := c.Install(nil, "2.0.4", "full", "--fw=1.3"); err == nil || !strings.Contains(err.Error(), "bad iPod GUID") {
		t.Fatalf("bad GUID: %v", err)
	}
	if _, err := c.do(Request{Cmd: "setup-usb"}, nil); err == nil || !strings.Contains(err.Error(), "unknown request") {
		t.Fatalf("unknown request: %v", err)
	}
	if afters != 0 {
		t.Fatalf("refused requests ran: After = %d", afters)
	}
}

func TestHelperGone(t *testing.T) {
	evR, evW := io.Pipe()
	reqR, reqW := io.Pipe()
	go func() {
		_ = sendReady(evW)
		buf := make([]byte, 512)
		_, _ = reqR.Read(buf) // take the request, then die
		evW.Close()
	}()
	c, err := NewClient(evR, reqW, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Install(nil, "2.0.4", "full", ""); !errors.Is(err, ErrGone) {
		t.Fatalf("err = %v; want ErrGone", err)
	}
	if _, err := c.Info(); !errors.Is(err, ErrGone) {
		t.Fatalf("after the helper is gone: %v", err)
	}
}

func TestRefusal(t *testing.T) {
	evR, evW := io.Pipe()
	go func() {
		_ = sendRefusal(evW, errors.New("not authorized to manage the iPod"))
		evW.Close()
	}()
	if _, err := NewClient(evR, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("err = %v", err)
	}
}

func TestAbortWhileRunning(t *testing.T) {
	afters := 0
	ops := fakeOps(t, &afters)
	asked := make(chan struct{})
	ops.Abort = func() error { close(asked); return nil }
	ops.Restore = func(ui flow.UI, fw string) error {
		<-asked // a long wait the abort ends
		return fmt.Errorf("%w: nothing was written to the iPod", flow.ErrAborted)
	}
	c, _ := session(t, ops)
	defer c.Close()
	done := make(chan error, 1)
	go func() { done <- c.Restore(nil, "") }()
	time.Sleep(50 * time.Millisecond) // the request is running
	if err := c.Abort(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, flow.ErrAborted) || !strings.Contains(err.Error(), "nothing was written") {
			t.Fatalf("Restore after abort = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the abort didn't reach the running request")
	}
}

// TestOutcomeCrossesTheHelper: whether a flow wrote to the iPod, and the
// note to show after its error, reach the GUI as the flow said them.
func TestOutcomeCrossesTheHelper(t *testing.T) {
	afters := 0
	ops := fakeOps(t, &afters)
	results := []error{
		flow.WithOutcome(errors.New("the iPod didn't appear in DFU mode"), false, flow.NothingWritten),
		flow.WithOutcome(fmt.Errorf("%w: nothing was written to the iPod; it's as it was", flow.ErrAborted),
			false, ""),
		flow.WithOutcome(errors.New("flash failed"), true, flow.WrittenNote),
	}
	n := 0
	ops.Restore = func(ui flow.UI, fw string) error { n++; return results[n-1] }
	c, _ := session(t, ops)
	defer c.Close()
	for i, want := range results {
		err := c.Restore(nil, "")
		if err == nil || err.Error() != want.Error() || flow.Written(err) != flow.Written(want) ||
			flow.OutcomeNote(err) != flow.OutcomeNote(want) ||
			errors.Is(err, flow.ErrAborted) != errors.Is(want, flow.ErrAborted) {
			t.Fatalf("%d: got %v (written %v, note %q)", i, err, flow.Written(err), flow.OutcomeNote(err))
		}
	}
}

// eraseUI answers the erase question as told, and keeps it.
type eraseUI struct {
	discard
	ok    bool
	fs    diskfmt.FS
	asked []flow.EraseRequest
}

func (u *eraseUI) ConfirmErase(req flow.EraseRequest) (bool, diskfmt.FS) {
	u.asked = append(u.asked, req)
	return u.ok, u.fs
}

// TestEraseQuestionCrossesTheHelper: the flow's one question reaches the
// GUI's UI and its answer the flow; a UI that can't ask answers no.
func TestEraseQuestionCrossesTheHelper(t *testing.T) {
	afters := 0
	ops := fakeOps(t, &afters)
	type answer struct {
		ok bool
		fs diskfmt.FS
	}
	got := make(chan answer, 1)
	ops.Restore = func(ui flow.UI, fw string) error {
		ok, fs := ui.(flow.ErasePrompter).ConfirmErase(flow.EraseRequest{Kind: flow.AskFormat, Text: "erase?",
			Choices: []diskfmt.FS{diskfmt.FAT32, diskfmt.HFSPlus}})
		got <- answer{ok, fs}
		return nil
	}
	c, _ := session(t, ops)
	defer c.Close()

	ui := &eraseUI{ok: true, fs: diskfmt.HFSPlus}
	if err := c.Restore(ui, ""); err != nil {
		t.Fatal(err)
	}
	if a := <-got; !a.ok || a.fs != diskfmt.HFSPlus {
		t.Errorf("the flow got %+v", a)
	}
	if len(ui.asked) != 1 || ui.asked[0].Text != "erase?" || len(ui.asked[0].Choices) != 2 ||
		ui.asked[0].Kind != flow.AskFormat {
		t.Errorf("asked %+v", ui.asked)
	}
	for _, ui := range []flow.UI{&eraseUI{}, nil} {
		if err := c.Restore(ui, ""); err != nil {
			t.Fatal(err)
		}
		if a := <-got; a.ok {
			t.Errorf("%T: the flow got a yes", ui)
		}
	}
}

// TestPartitionCrossesTheHelper: the menu's music partition check runs in
// the helper; a helper without it says so.
func TestPartitionCrossesTheHelper(t *testing.T) {
	ran := 0
	ops := Ops{Partition: func(ui flow.UI) error {
		ran++
		ui.Step(2, 2, "Check the music partition")
		return nil
	}}
	c, _ := session(t, ops)
	rec := &recorder{}
	if err := c.Partition(rec); err != nil || ran != 1 || len(rec.events) != 1 {
		t.Fatalf("Partition = %v, ran %d, events %v", err, ran, rec.events)
	}
	c.Close()
	c, _ = session(t, Ops{})
	defer c.Close()
	if err := c.Partition(nil); err == nil || !strings.Contains(err.Error(), "can't check the music partition") {
		t.Fatalf("no Partition op: %v", err)
	}
}
