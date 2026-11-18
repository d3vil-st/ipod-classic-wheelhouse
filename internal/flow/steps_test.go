// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// said is a UI that remembers what a step said.
type said struct{ infos, instructs []string }

func (s *said) Step(int, int, string)      {}
func (s *said) Info(text string)           { s.infos = append(s.infos, text) }
func (s *said) Instruct(text string)       { s.instructs = append(s.instructs, text) }
func (s *said) Progress(string, float64)   {}
func (s *said) Detected(device.DeviceInfo) {}

func (s *said) all() string {
	return strings.Join(s.infos, "\n") + "\n" + strings.Join(s.instructs, "\n")
}

// fakeFirstSteps replaces the device calls of the install's first two
// steps: readWait and identify answer in turn (the last one repeated);
// the DFU wait finds the iPod at once and counts its calls.
func fakeFirstSteps(t *testing.T, diskMode, dfu bool, readWait []error, identify []error) (dfuWaits *int) {
	t.Helper()
	if !bundle.Embedded("2.0.4", bundle.DefaultProfile) {
		t.Skip("no embedded 2.0.4 recipe in this build")
	}
	saved := []any{present, readWaitDisk, identifyDevice, enterWaitDFU}
	t.Cleanup(func() {
		present = saved[0].(func() (bool, bool))
		readWaitDisk = saved[1].(func(*device.Device) error)
		identifyDevice = saved[2].(func(*device.Device) (device.DeviceInfo, error))
		enterWaitDFU = saved[3].(func(time.Duration, *device.Binding) (*device.Device, error))
	})
	present = func() (bool, bool) { return diskMode, dfu }
	r, i := 0, 0
	readWaitDisk = func(d *device.Device) error {
		if !d.StopInDFU {
			t.Error("the model is read by a wait that doesn't stop in DFU")
		}
		if len(readWait) == 0 {
			t.Fatal("waited for disk mode")
		}
		err := readWait[min(r, len(readWait)-1)]
		r++
		return err
	}
	identifyDevice = func(*device.Device) (device.DeviceInfo, error) {
		if len(identify) == 0 {
			t.Fatal("read the model")
		}
		err := identify[min(i, len(identify)-1)]
		i++
		if err != nil {
			return device.DeviceInfo{}, err
		}
		return device.DeviceInfo{UpdaterFamilyID: 35, Model: device.FamilyFirmware[35].Model,
			Firmware: "2.0.4", FireWireGUID: aClassic.Serial}, nil
	}
	n := 0
	enterWaitDFU = func(time.Duration, *device.Binding) (*device.Device, error) {
		n++
		return &device.Device{}, nil
	}
	return &n
}

func installState(ui UI, opts Options) *state {
	return &state{ui: ui, opts: opts, recipe: newRecipeSource("", "2.0.4", ""),
		requested: opts.Firmware, bound: newClassic()}
}

// TestInstallSteps: one mode per step, said plainly.
func TestInstallSteps(t *testing.T) {
	var names []string
	for _, s := range Steps {
		names = append(names, s.Name)
	}
	want := "Read the iPod|Put the iPod into DFU mode|Get and decrypt Apple's firmware|" +
		"Install the bootloader patch|Restart into Apple's firmware|Flash the custom firmware|" +
		"Restart|Check that it started"
	if got := strings.Join(names, "|"); got != want {
		t.Fatalf("steps:\n%s\nwant\n%s", got, want)
	}
	for _, text := range []string{instructRead, instructDFU, instructConnectDFU, textNoDFU, textNoDiskMode,
		textLostDiskMode, NothingWritten, nothingWrittenDFU, WrittenNote} {
		if strings.Contains(strings.ToLower(text), "wheelhouse") || strings.Contains(text, "05ac") {
			t.Errorf("not for people (or the command line): %q", text)
		}
	}
}

// TestReadThenDFU: the model is read in disk mode (the user told to keep
// it as it is), then DFU is asked for.
func TestReadThenDFU(t *testing.T) {
	waits := fakeFirstSteps(t, true, false, []error{nil}, []error{nil})
	onBus(t, []device.AttachedIPod{aClassic})
	ui := &said{}
	st := installState(ui, Options{})
	if err := stepReadIPod(st); err != nil || !st.identified || st.of != "2.0.4" || st.inDFU {
		t.Fatalf("read: %v, %+v", err, st)
	}
	if len(ui.instructs) != 1 || ui.instructs[0] != instructRead {
		t.Fatalf("instructions while reading: %q", ui.instructs)
	}
	if err := stepEnterDFU(st); err != nil || *waits != 1 || !st.inDFU {
		t.Fatalf("DFU: %v, %d waits", err, *waits)
	}
	if ui.instructs[len(ui.instructs)-1] != instructDFU || !strings.Contains(ui.all(), "waiting for the iPod in DFU mode…") ||
		ui.infos[len(ui.infos)-1] != "iPod in DFU mode" {
		t.Fatalf("said:\n%s", ui.all())
	}
}

// TestDFUWhileReading: the user is quicker than the instructions. The iPod
// going into DFU while its model is read (the wait for disk mode stops on
// it, or the read fails as it leaves) carries on to DFU at once, on the
// requested or default firmware, never waiting for disk mode again.
func TestDFUWhileReading(t *testing.T) {
	cases := []struct {
		name     string
		readWait []error
		identify []error
		bus      [][]device.AttachedIPod
	}{
		{"while it settles", []error{device.ErrInDFU}, nil,
			[][]device.AttachedIPod{{aClassic}, {aClassicDFU}}},
		{"during the read", []error{nil, device.ErrInDFU}, []error{errors.New("USBMS: no device")},
			[][]device.AttachedIPod{{aClassic}, {aClassicDFU}}},
		{"the read fails on its way", []error{nil, device.ErrInDFU}, []error{errors.New("USBMS: pipe error")},
			[][]device.AttachedIPod{{aClassic}, nil, {aClassicDFU}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			waits := fakeFirstSteps(t, true, false, c.readWait, c.identify)
			onBus(t, c.bus...)
			ui := &said{}
			st := installState(ui, Options{})
			if err := stepReadIPod(st); err != nil {
				t.Fatalf("read: %v\n%s", err, ui.all())
			}
			if st.identified || st.of != "2.0.4" || !st.inDFU {
				t.Fatalf("state %+v", st)
			}
			if !strings.Contains(ui.all(), "Using Apple's firmware 2.0.4") ||
				!strings.Contains(ui.all(), "confirmed before the custom firmware is flashed") {
				t.Fatalf("said:\n%s", ui.all())
			}
			before := len(ui.instructs)
			if err := stepEnterDFU(st); err != nil || *waits != 1 {
				t.Fatalf("DFU: %v, %d waits", err, *waits)
			}
			if len(ui.instructs) != before {
				t.Fatalf("asked for DFU again: %q", ui.instructs[before:])
			}
		})
	}
	// Chosen on the start page (or --fw): that firmware.
	fakeFirstSteps(t, true, false, []error{device.ErrInDFU}, nil)
	onBus(t, []device.AttachedIPod{aClassicDFU})
	ui := &said{}
	st := installState(ui, Options{Firmware: "2.0.4"})
	if err := stepReadIPod(st); err != nil || st.of != "2.0.4" || !strings.Contains(ui.all(), "Using Apple's firmware 2.0.4") {
		t.Fatalf("%v\n%s", err, ui.all())
	}
	// A read that fails with the iPod still in disk mode is a failure.
	fakeFirstSteps(t, true, false, []error{nil}, []error{errors.New("Identify: INQUIRY failed")})
	onBus(t, []device.AttachedIPod{aClassic})
	if err := stepReadIPod(installState(&said{}, Options{})); err == nil || !strings.Contains(err.Error(), "INQUIRY") {
		t.Fatalf("got %v", err)
	}
}

// TestAlreadyRead: an iPod the GUI read on its start page isn't read
// again; the install binds to it (its serial, and its port in disk mode),
// and another iPod in disk mode is refused.
func TestAlreadyRead(t *testing.T) {
	waits := fakeFirstSteps(t, true, false, nil, nil) // any read fails the test
	onBus(t, []device.AttachedIPod{aClassic})
	ui := &said{}
	st := installState(ui, Options{Firmware: "2.0.4", IPodGUID: aClassic.Serial})
	if err := stepReadIPod(st); err != nil {
		t.Fatal(err)
	}
	if !st.identified || st.of != "2.0.4" || st.bound.Serial != aClassic.Serial || st.bound.Port != "1-2" {
		t.Fatalf("state %+v, bound %+v", st, st.bound)
	}
	if len(ui.instructs) != 0 || !strings.Contains(ui.all(), "Model already read") {
		t.Fatalf("said:\n%s", ui.all())
	}
	if err := stepEnterDFU(st); err != nil || *waits != 1 || ui.instructs[0] != instructDFU {
		t.Fatalf("DFU: %v, %q", err, ui.instructs)
	}
	// Another iPod is connected now.
	onBus(t, []device.AttachedIPod{anotherClassic})
	err := stepReadIPod(installState(&said{}, Options{Firmware: "2.0.4", IPodGUID: aClassic.Serial}))
	if !errors.Is(err, device.ErrOtherIPod) {
		t.Fatalf("another iPod: %v", err)
	}
	// Already in DFU: on to the DFU step, which finds it.
	onBus(t, []device.AttachedIPod{aClassicDFU})
	st = installState(&said{}, Options{Firmware: "2.0.4", IPodGUID: aClassic.Serial})
	if err := stepReadIPod(st); err != nil || !st.inDFU || !st.identified {
		t.Fatalf("in DFU: %v, %+v", err, st)
	}
	// Without the firmware the GUID isn't enough: the model is read.
	fakeFirstSteps(t, true, false, []error{nil}, []error{nil})
	onBus(t, []device.AttachedIPod{aClassic})
	st = installState(&said{}, Options{IPodGUID: aClassic.Serial})
	if err := stepReadIPod(st); err != nil || !st.identified {
		t.Fatalf("no firmware: %v", err)
	}
}

// TestPlainTimeouts: a wait that runs out says what happened and what to
// do, without the USB layer's names.
func TestPlainTimeouts(t *testing.T) {
	fakeFirstSteps(t, true, false, nil, nil)
	late := fmt.Errorf("WaitDFU: no iPod in DFU (05ac:1223) after 2m0s: %w", device.ErrTimedOut)
	enterWaitDFU = func(time.Duration, *device.Binding) (*device.Device, error) { return nil, late }
	onBus(t, []device.AttachedIPod{aClassic})
	ui := &said{}
	err := stepEnterDFU(installState(ui, Options{}))
	if err == nil || err.Error() != textNoDFU || !errors.Is(err, device.ErrTimedOut) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(err.Error(), "within 2 minutes: hold Menu+Select about 8 seconds") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(ui.all(), "WaitDFU") || strings.Contains(ui.all(), "05ac") {
		t.Fatalf("the USB layer's terms are shown:\n%s", ui.all())
	}
	// Nothing connected: connect it first.
	onBus(t, nil)
	ui = &said{}
	_ = stepEnterDFU(installState(ui, Options{}))
	if len(ui.instructs) != 1 || ui.instructs[0] != instructConnectDFU {
		t.Fatalf("nothing connected: %q", ui.instructs)
	}

	// The reported case: the iPod in DFU before the read, on a system
	// where the wait for disk mode ran out.
	lateDisk := fmt.Errorf("WaitDiskMode: no iPod in disk mode (05ac:1261) after 60s: %w", device.ErrTimedOut)
	fakeFirstSteps(t, true, false, []error{lateDisk}, nil)
	onBus(t, []device.AttachedIPod{aClassic})
	err = stepReadIPod(installState(&said{}, Options{}))
	if err == nil || err.Error() != textNoDiskMode || strings.Contains(err.Error(), "WaitDiskMode") {
		t.Fatalf("got %v", err)
	}
}

// TestWritten: a flow's error says whether anything was written to the
// iPod: not before a write begins, from then on; and what to say after it.
func TestWritten(t *testing.T) {
	ui := NewTextUI(&bytes.Buffer{})
	boom := errors.New("boom")
	beginRun()
	startFlow(ui)
	if err := ended(boom, false); Written(err) || OutcomeNote(err) != NothingWritten || !errors.Is(err, boom) {
		t.Fatalf("before a write: %v %q", Written(err), OutcomeNote(err))
	}
	if err := ended(boom, true); Written(err) || OutcomeNote(err) != nothingWrittenDFU ||
		!strings.Contains(OutcomeNote(err), "restart it: hold Menu+Select") {
		t.Fatalf("before a write, in DFU: %q", OutcomeNote(err))
	}
	if err := ended(stopped(stoppedNothing), false); Written(err) || OutcomeNote(err) != "" ||
		!errors.Is(err, ErrAborted) {
		t.Fatalf("a stop: %v %q", Written(err), OutcomeNote(err))
	}
	if err := beginWrite(ui); err != nil {
		t.Fatal(err)
	}
	endWrite(ui)
	endFlow(ui)
	if err := ended(boom, true); !Written(err) || OutcomeNote(err) != WrittenNote {
		t.Fatalf("after a write: %v %q", Written(err), OutcomeNote(err))
	}
	// The next flow starts clean.
	beginRun()
	if err := ended(boom, false); Written(err) {
		t.Fatal("a new flow inherited the old write")
	}
	if Written(nil) || !Written(boom) || OutcomeNote(boom) != WrittenNote || ended(nil, false) != nil {
		t.Fatal("unmarked errors")
	}

	// As the macOS app reads it.
	var buf bytes.Buffer
	j := NewJSONUI(&buf)
	beginRun()
	j.Finish(ended(boom, false))
	beginRun()
	startFlow(ui)
	_ = beginWrite(ui)
	endWrite(ui)
	j.Finish(ended(boom, false))
	j.Finish(nil)
	var events []map[string]any
	sc := bufio.NewScanner(&buf)
	for sc.Scan() {
		var e map[string]any
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	if len(events) != 3 || events[0]["written"] != false || events[0]["note"] != NothingWritten ||
		events[1]["written"] != true || events[1]["note"] != WrittenNote || events[2]["written"] != nil {
		t.Fatalf("events %v", events)
	}
}

// TestRunFailsBeforeWriting: an install that ends in its first steps
// says nothing was written, in plain words.
func TestRunFailsBeforeWriting(t *testing.T) {
	t.Setenv("WHEELHOUSE_FW", "")
	lateDisk := fmt.Errorf("WaitDiskMode: no iPod in disk mode (05ac:1261) after 60s: %w", device.ErrTimedOut)
	fakeFirstSteps(t, true, false, []error{lateDisk}, nil)
	onBus(t, []device.AttachedIPod{aClassic})
	err := Run(NewTextUI(&bytes.Buffer{}), Options{})
	if err == nil || Written(err) || OutcomeNote(err) != NothingWritten ||
		err.Error() != "1. Read the iPod: "+textNoDiskMode {
		t.Fatalf("got %v (written %v, note %q)", err, Written(err), OutcomeNote(err))
	}
	// Stopped while waiting for DFU: nothing written either.
	fakeFirstSteps(t, true, false, []error{nil}, []error{nil})
	enterWaitDFU = func(time.Duration, *device.Binding) (*device.Device, error) { return nil, ErrAborted }
	err = Run(NewTextUI(&bytes.Buffer{}), Options{})
	if !errors.Is(err, ErrAborted) || Written(err) || !strings.Contains(err.Error(), "it's as it was") {
		t.Fatalf("stopped: %v (written %v)", err, Written(err))
	}
}
