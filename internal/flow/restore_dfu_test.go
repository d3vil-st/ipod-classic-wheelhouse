// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// dfuFakes is the USB side of a restore from DFU: one iPod classic that
// moves through DFU → WTF → the recovery firmware's disk mode → restart,
// as the faked device calls drive it, and what each call was given.
type dfuFakes struct {
	mu    sync.Mutex
	mode  string // on the bus now: device.ModeDFU, ModeWTF, ModeDisk, "" (none), restarting
	port  string
	pid   uint16 // the WTF loader's product ID
	extra []device.AttachedIPod

	b          *device.Binding // the run's binding, as WaitDFU got it
	calls      []string
	loader     []byte // sent in DFU
	recovery   []byte // sent in WTF
	flashed    []byte
	info       device.DeviceInfo // the recovery firmware's SysInfo; zero: none
	identErr   error
	backInDFU  bool // after the restart: DFU, not disk mode
	afterSteps func(call string)
}

const testGUID = "000A270021414D71"

var (
	fakeWTF      = []byte("8702 the WTF loader")
	fakeRecovery = []byte("8702 the recovery firmware")
	fakeMSE      = []byte("the stock MSE")
)

// restarting: the iPod is off the bus once, then back in disk mode (or in
// DFU, backInDFU).
const restarting = "restarting"

func (f *dfuFakes) get() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mode
}

func (f *dfuFakes) set(mode string) {
	f.mu.Lock()
	f.mode = mode
	f.mu.Unlock()
}

func (f *dfuFakes) list() []device.AttachedIPod {
	var out []device.AttachedIPod
	mode := f.get()
	if mode == restarting {
		if f.backInDFU {
			f.set(device.ModeDFU)
		} else {
			f.set(device.ModeDisk) // it starts Apple's firmware
		}
		return f.extra
	}
	switch mode {
	case device.ModeDFU:
		out = append(out, device.AttachedIPod{Kind: device.KindClassic, Mode: device.ModeDFU, Port: f.port,
			PID: device.USBProductDFU})
	case device.ModeWTF:
		kind := device.KindClassic
		if f.pid == device.USBProductWTFNano3 {
			kind = device.KindNano3G
		}
		out = append(out, device.AttachedIPod{Kind: kind, Mode: device.ModeWTF, Port: f.port, PID: f.pid})
	case device.ModeDisk:
		out = append(out, device.AttachedIPod{Kind: device.KindClassic, Mode: device.ModeDisk, Port: f.port,
			Serial: testGUID, PID: device.USBMSProductID})
	}
	return append(out, f.extra...)
}

func (f *dfuFakes) did(call string) {
	f.calls = append(f.calls, call)
	if f.afterSteps != nil {
		f.afterSteps(call)
	}
}

// fakeDFURestore installs f in place of the device layer.
func fakeDFURestore(t *testing.T, f *dfuFakes) {
	t.Helper()
	withRecords(t)
	saved := []any{dfuWaitDFU, dfuWaitWTF, dfuSendLoader, dfuSendFirmware, dfuWaitDisk, dfuIdentify,
		dfuFlash, dfuReboot, loadRecovery, loadStockMSE, listIPods, present, readIPodInfo,
		sysInfoFromDisk, dfuStillDFUWait, restoreStartWait, dataFwPartFits, dfuSyncClock}
	t.Cleanup(func() {
		dfuWaitDFU = saved[0].(func(time.Duration, *device.Binding) (*device.Device, error))
		dfuWaitWTF = saved[1].(func(time.Duration, *device.Binding) (*device.Device, uint16, error))
		dfuSendLoader = saved[2].(func(*device.Device, []byte) error)
		dfuSendFirmware = saved[3].(func(*device.Device, []byte) error)
		dfuWaitDisk = saved[4].(func(*device.Device) error)
		dfuIdentify = saved[5].(func(*device.Device) (device.DeviceInfo, error))
		dfuFlash = saved[6].(func(*device.Device, []byte, func(int)) error)
		dfuReboot = saved[7].(func(*device.Device) error)
		loadRecovery = saved[8].(func(device.RecoveryImage, string, string) ([]byte, error))
		loadStockMSE = saved[9].(func(UI, RestoreOptions, *device.FirmwarePins, string, int, int) ([]byte, error))
		listIPods = saved[10].(func() ([]device.AttachedIPod, bool))
		present = saved[11].(func() (bool, bool))
		readIPodInfo = saved[12].(func() (device.DeviceInfo, []byte, error))
		sysInfoFromDisk = saved[13].(bool)
		dfuStillDFUWait = saved[14].(time.Duration)
		dataFwPartFits = saved[16].(func(*device.Device, int) (uint32, bool, error))
		dfuSyncClock = saved[17].(func(*device.Device) ([]byte, []byte, time.Duration, error))
		restoreStartWait = saved[15].(time.Duration)
	})
	t.Setenv("WHEELHOUSE_IPSW_CACHE", t.TempDir())
	if f.port == "" {
		f.port = "1-2"
	}
	if f.pid == 0 {
		f.pid = device.USBProductWTF2009
	}
	dfuStillDFUWait = 0
	restoreStartWait = time.Second
	sysInfoFromDisk = true
	listIPods = func() ([]device.AttachedIPod, bool) { return f.list(), true }
	present = func() (bool, bool) { m := f.get(); return m == device.ModeDisk, m == device.ModeDFU }
	readIPodInfo = func() (device.DeviceInfo, []byte, error) {
		if f.get() != device.ModeDisk {
			return device.DeviceInfo{}, nil, device.ErrNoIPodSG
		}
		return device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 35, Model: "iPod classic (late 2009)",
			Firmware: "2.0.4"}, nil, nil
	}
	dfuWaitDFU = func(_ time.Duration, b *device.Binding) (*device.Device, error) {
		f.did("wait DFU")
		f.b = b
		p, err := b.Check(f.list(), device.KindClassic, device.ModeDFU)
		if err != nil {
			return nil, err
		}
		b.Bind(p)
		return &device.Device{}, nil
	}
	dfuSendLoader = func(_ *device.Device, img []byte) error {
		f.did("send loader")
		f.loader = img
		f.set(device.ModeWTF)
		return nil
	}
	dfuWaitWTF = func(_ time.Duration, b *device.Binding) (*device.Device, uint16, error) {
		f.did("wait WTF")
		f.b = b
		if f.get() == device.ModeWTF && f.pid == device.USBProductWTFNano3 {
			return nil, 0, device.ErrNano3G
		}
		p, err := b.Check(f.list(), device.KindClassic, device.ModeWTF)
		if err != nil {
			return nil, 0, err
		}
		b.Bind(p)
		return &device.Device{}, f.pid, nil
	}
	dfuSendFirmware = func(_ *device.Device, img []byte) error {
		f.did("send recovery firmware")
		f.recovery = img
		f.set(device.ModeDisk)
		return nil
	}
	dfuWaitDisk = func(d *device.Device) error {
		f.did("wait disk mode")
		p, err := d.Bound.Check(f.list(), device.KindClassic, device.ModeDisk)
		if err != nil {
			return err
		}
		d.Bound.Bind(p)
		if f.flashed == nil { // the recovery firmware, before the flash
			p.Serial = "RAM firmware's own" // what it may answer with
			d.Bound.Serial = p.Serial
		}
		return nil
	}
	dfuIdentify = func(d *device.Device) (device.DeviceInfo, error) {
		f.did("identify")
		if f.identErr != nil {
			return device.DeviceInfo{}, f.identErr
		}
		if f.info.UpdaterFamilyID == 0 {
			return device.DeviceInfo{}, errors.New("VPD page 0xc0: no SysInfo")
		}
		return f.info, d.Bound.CheckInfo(f.info)
	}
	dfuSyncClock = func(*device.Device) ([]byte, []byte, time.Duration, error) {
		return nil, nil, 0, errors.New("no clock in this test")
	}
	dataFwPartFits = func(*device.Device, int) (uint32, bool, error) {
		return device.DefaultFirmwarePartitionKiB, true, nil
	}
	dfuFlash = func(_ *device.Device, mse []byte, progress func(int)) error {
		f.did("flash")
		f.flashed = mse
		progress(100)
		return nil
	}
	dfuReboot = func(*device.Device) error {
		f.did("restart")
		f.set(restarting)
		return nil
	}
	loadRecovery = func(img device.RecoveryImage, dir, local string) ([]byte, error) {
		f.did("get " + img.Bundle)
		if img.Bundle == device.WTFImage.Bundle {
			return fakeWTF, nil
		}
		return fakeRecovery, nil
	}
	loadStockMSE = func(ui UI, opts RestoreOptions, override *device.FirmwarePins, fw string, n, total int) ([]byte, error) {
		ui.Step(n, total, "Get Apple's firmware "+fw)
		f.did("get MSE " + fw)
		return fakeMSE, nil
	}
}

// stepUI records the steps a flow reports, and everything it says.
type stepUI struct {
	TextUI
	steps []string
	out   *bytes.Buffer
}

func newStepUI() *stepUI {
	var buf bytes.Buffer
	return &stepUI{TextUI: *NewTextUI(&buf), out: &buf}
}

func (u *stepUI) Step(n, total int, title string) {
	u.steps = append(u.steps, fmt.Sprintf("%d/%d %s", n, total, title))
	u.TextUI.Step(n, total, title)
}

// TestRestoreFromDFU: an iPod in DFU is restored through Apple's recovery
// loader and recovery firmware, in this order, and the stock MSE is flashed
// once both run; the run is bound to its USB port, then to its serial.
func TestRestoreFromDFU(t *testing.T) {
	f := &dfuFakes{mode: device.ModeDFU}
	fakeDFURestore(t, f)
	ui := newStepUI()
	if err := Restore(ui, RestoreOptions{}); err != nil {
		t.Fatalf("%v\n%s", err, ui.out)
	}
	t.Logf("output:\n%s", ui.out)
	want := []string{"wait DFU", "get x12230000_Recovery.ipsw", "send loader", "wait WTF",
		"get x12470000_Recovery.ipsw", "get MSE 2.0.4", "send recovery firmware", "wait disk mode",
		"identify", "flash", "restart", "wait disk mode"} // the last: the music volume's check
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls %q", f.calls)
	}
	steps := []string{"1/8 Wait for the iPod in DFU mode", "2/8 Get Apple's recovery mode",
		"3/8 Start recovery mode", "4/8 Get Apple's recovery firmware",
		"5/8 Get Apple's firmware 2.0.4", "6/8 Start the recovery firmware",
		"7/8 Flash Apple's firmware", "8/8 Check that it started"}
	if !slices.Equal(ui.steps, steps) {
		t.Fatalf("steps %q", ui.steps)
	}
	if !bytes.Equal(f.loader, fakeWTF) || !bytes.Equal(f.recovery, fakeRecovery) || !bytes.Equal(f.flashed, fakeMSE) {
		t.Fatal("sent the wrong images")
	}
	if f.b.Port != "1-2" || f.b.Serial != testGUID {
		t.Fatalf("binding %+v", f.b)
	}
	out := ui.out.String()
	for _, say := range []string{"your music stays", "iPod classic (late 2009)",
		"Keep it connected", "runs Apple's firmware 2.0.4"} {
		if !strings.Contains(out, say) {
			t.Errorf("doesn't say %q:\n%s", say, out)
		}
	}
}

// TestRestoreFromDFUByModel: the recovery loader's product ID picks the
// recovery firmware and the stock firmware; the recovery firmware's SysInfo,
// when it reports one, must agree.
func TestRestoreFromDFUByModel(t *testing.T) {
	f := &dfuFakes{mode: device.ModeDFU, pid: device.USBProductWTF6G,
		info: device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 24}}
	fakeDFURestore(t, f)
	readIPodInfo = func() (device.DeviceInfo, []byte, error) {
		return device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 24}, nil, nil
	}
	if err := Restore(newStepUI(), RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "get x12410000_Recovery.ipsw") || !slices.Contains(f.calls, "get MSE 1.1.2") {
		t.Fatalf("calls %q", f.calls)
	}

	// The 2.0.5 model: its recovery firmware and 2.0.5, whichever family
	// its SysInfo reports (38, or 35 like the 2.0.4 model).
	for _, family := range []int{38, 35} {
		f = &dfuFakes{mode: device.ModeDFU, pid: device.USBProductWTF205,
			info: device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: family}}
		fakeDFURestore(t, f)
		readIPodInfo = func() (device.DeviceInfo, []byte, error) {
			return device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 38}, nil, nil
		}
		if err := Restore(newStepUI(), RestoreOptions{}); err != nil {
			t.Fatalf("family %d: %v", family, err)
		}
		if !slices.Contains(f.calls, "get x12500000_Recovery.ipsw") || !slices.Contains(f.calls, "get MSE 2.0.5") {
			t.Fatalf("family %d: calls %q", family, f.calls)
		}
	}

	// The 2008 model: its recovery firmware (2.0.0's) and 2.0.1.
	f = &dfuFakes{mode: device.ModeDFU, pid: device.USBProductWTF2008,
		info: device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 33}}
	fakeDFURestore(t, f)
	readIPodInfo = func() (device.DeviceInfo, []byte, error) {
		return device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 33}, nil, nil
	}
	if err := Restore(newStepUI(), RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "get x12450000_Recovery.ipsw") || !slices.Contains(f.calls, "get MSE 2.0.1") {
		t.Fatalf("2008: calls %q", f.calls)
	}

	// The late-2009 model: 2.0.4, or the one of its firmwares asked for.
	for requested, want := range map[string]string{"": "2.0.4", "2.0.2": "2.0.2", "2.0.3": "2.0.3"} {
		f = &dfuFakes{mode: device.ModeDFU, pid: device.USBProductWTF2009,
			info: device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 35}}
		fakeDFURestore(t, f)
		if err := Restore(newStepUI(), RestoreOptions{Firmware: requested}); err != nil {
			t.Fatalf("late 2009, --fw %q: %v", requested, err)
		}
		if !slices.Contains(f.calls, "get x12470000_Recovery.ipsw") || !slices.Contains(f.calls, "get MSE "+want) {
			t.Fatalf("late 2009, --fw %q: calls %q", requested, f.calls)
		}
	}

	// SysInfo says another family: refused before the flash.
	f = &dfuFakes{mode: device.ModeDFU, pid: device.USBProductWTF6G,
		info: device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 35}}
	fakeDFURestore(t, f)
	err := Restore(newStepUI(), RestoreOptions{})
	if err == nil || !strings.Contains(err.Error(), "UpdaterFamilyID 35") || slices.Contains(f.calls, "flash") {
		t.Fatalf("got %v, calls %q", err, f.calls)
	}
}

// TestRestoreFromDFURefusals: each refusal comes before anything is
// written, and says how to get the iPod out of Apple's recovery loader.
func TestRestoreFromDFURefusals(t *testing.T) {
	cases := []struct {
		name  string
		f     *dfuFakes
		opts  RestoreOptions
		err   error
		says  string
		calls int // device calls made
	}{
		{"unknown WTF ID", &dfuFakes{mode: device.ModeDFU, pid: 0x12ff}, RestoreOptions{},
			nil, "05ac:12ff", 4},
		{"nano 3G", &dfuFakes{mode: device.ModeDFU, pid: device.USBProductWTFNano3}, RestoreOptions{},
			device.ErrNano3G, "Menu+Select", 4},
		{"--fw for the other model", &dfuFakes{mode: device.ModeDFU, pid: device.USBProductWTF6G},
			RestoreOptions{Firmware: "2.0.4"}, nil, "refusing --fw 2.0.4", 4},
		{"SysInfo from another iPod", &dfuFakes{mode: device.ModeDFU, identErr: &device.OtherIPodError{}},
			RestoreOptions{}, device.ErrOtherIPod, "nothing was written", 9},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeDFURestore(t, c.f)
			err := Restore(newStepUI(), c.opts)
			if err == nil || (c.err != nil && !errors.Is(err, c.err)) || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("got %v", err)
			}
			if !strings.Contains(err.Error(), "nothing was written") {
				t.Errorf("doesn't say nothing was written: %v", err)
			}
			if len(c.f.calls) != c.calls || slices.Contains(c.f.calls, "flash") {
				t.Fatalf("calls %q", c.f.calls)
			}
		})
	}
}

// TestRestoreFromDFUOneIPod: a second iPod before the loader is sent, or
// the iPod on another port in WTF mode, stops the run with nothing sent or
// written.
func TestRestoreFromDFUOneIPod(t *testing.T) {
	f := &dfuFakes{mode: device.ModeDFU}
	fakeDFURestore(t, f)
	f.afterSteps = func(call string) {
		if call == "get x12230000_Recovery.ipsw" {
			f.extra = []device.AttachedIPod{a55G}
		}
	}
	err := Restore(newStepUI(), RestoreOptions{})
	if !errors.Is(err, device.ErrSeveralIPods) || !strings.Contains(err.Error(), "nothing was sent") ||
		slices.Contains(f.calls, "send loader") {
		t.Fatalf("got %v, calls %q", err, f.calls)
	}

	f = &dfuFakes{mode: device.ModeDFU}
	fakeDFURestore(t, f)
	f.afterSteps = func(call string) {
		if call == "send loader" {
			f.port = "1-4" // it came back on another port
		}
	}
	err = Restore(newStepUI(), RestoreOptions{})
	if !errors.Is(err, device.ErrOtherIPod) || !strings.Contains(err.Error(), "recovery (WTF) mode is on USB port 1-4") ||
		slices.Contains(f.calls, "send recovery firmware") {
		t.Fatalf("got %v, calls %q", err, f.calls)
	}
}

// TestRestoreFromWTF: an iPod a stopped run left in Apple's recovery loader
// is restored from there, without DFU or the loader.
func TestRestoreFromWTF(t *testing.T) {
	f := &dfuFakes{mode: device.ModeWTF}
	fakeDFURestore(t, f)
	if err := Restore(newStepUI(), RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.calls, "wait DFU") || slices.Contains(f.calls, "send loader") ||
		!slices.Contains(f.calls, "send recovery firmware") || !slices.Contains(f.calls, "flash") {
		t.Fatalf("calls %q", f.calls)
	}
}

// TestRestoreFromDFUStops: a stop before the flash says the iPod runs the
// recovery loader from RAM and how to reset it; nothing is flashed.
func TestRestoreFromDFUStops(t *testing.T) {
	f := &dfuFakes{mode: device.ModeDFU}
	fakeDFURestore(t, f)
	t.Cleanup(device.ResetAbort)
	f.afterSteps = func(call string) {
		if call == "get x12470000_Recovery.ipsw" {
			if err := Abort(); err != nil {
				t.Error(err)
			}
		}
	}
	loadStockMSE = func(UI, RestoreOptions, *device.FirmwarePins, string, int, int) ([]byte, error) {
		return nil, device.ErrAborted // the download stops
	}
	err := Restore(newStepUI(), RestoreOptions{})
	if !errors.Is(err, ErrAborted) || !strings.Contains(err.Error(), "recovery loader") ||
		!strings.Contains(err.Error(), "Menu+Select") || slices.Contains(f.calls, "flash") {
		t.Fatalf("got %v, calls %q", err, f.calls)
	}
}

// TestRestoreFromDFUBackInDFU: an iPod that comes back in DFU after the
// flash didn't take: say so.
func TestRestoreFromDFUBackInDFU(t *testing.T) {
	f := &dfuFakes{mode: device.ModeDFU, backInDFU: true}
	fakeDFURestore(t, f)
	err := Restore(newStepUI(), RestoreOptions{})
	if !errors.Is(err, errBackInDFU) {
		t.Fatalf("got %v", err)
	}
}

// TestRestoreStart: the path is picked by the mode the iPod is in; with
// nothing connected Restore asks for it and waits; --dfu waits for DFU.
func TestRestoreStart(t *testing.T) {
	f := &dfuFakes{}
	fakeDFURestore(t, f)
	for _, mode := range []string{device.ModeDisk, device.ModeDFU, device.ModeWTF} {
		f.set(mode)
		if got, err := restoreStart(newStepUI(), false); err != nil || got != mode {
			t.Fatalf("%s: %q, %v", mode, got, err)
		}
	}
	f.set(device.ModeDisk)
	go func() { time.Sleep(700 * time.Millisecond); f.set(device.ModeDFU) }()
	ui := newStepUI()
	if got, err := restoreStart(ui, true); err != nil || got != device.ModeDFU ||
		!strings.Contains(ui.out.String(), "hold Menu+Select") {
		t.Fatalf("--dfu: %q, %v\n%s", got, err, ui.out)
	}
	f.set("")
	go func() { time.Sleep(700 * time.Millisecond); f.set(device.ModeDFU) }()
	ui = newStepUI()
	if got, err := restoreStart(ui, false); err != nil || got != device.ModeDFU ||
		!strings.Contains(ui.out.String(), "restored from DFU") {
		t.Fatalf("nothing, then DFU: %q, %v\n%s", got, err, ui.out)
	}
	f.set("")
	if _, err := restoreStart(newStepUI(), false); err == nil || !strings.Contains(err.Error(), "no iPod") {
		t.Fatalf("nothing: %v", err)
	}
	f.mode, f.extra = device.ModeDFU, []device.AttachedIPod{a55G}
	if _, err := restoreStart(newStepUI(), false); !errors.Is(err, device.ErrSeveralIPods) {
		t.Fatalf("two: %v", err)
	}
	f.extra = nil
	f.mode, f.pid = device.ModeWTF, device.USBProductWTFNano3
	if _, err := restoreStart(newStepUI(), false); !errors.Is(err, device.ErrNano3G) {
		t.Fatalf("nano: %v", err)
	}
	if RestoresFromDFU() {
		t.Fatal("a nano 3G is restored from DFU")
	}
	f.pid = device.USBProductWTF2009
	if !RestoresFromDFU() {
		t.Fatal("a Classic in WTF mode isn't restored from DFU")
	}
}

// TestRestoresClearTheRecord: every restore that flashes Apple's firmware
// clears this installation's record of the bootloader patch (Apple's
// bootloader updater puts the stock one back): from disk mode; from DFU
// by the recovery firmware's SysInfo, even when the iPod then fails the
// check; and by its disk mode's USB serial where no SysInfo can be read.
// Another iPod's record stays.
func TestRestoresClearTheRecord(t *testing.T) {
	late2009 := device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 35,
		Model: "iPod classic (late 2009)", Firmware: "2.0.4"}
	cases := []struct {
		name    string
		f       *dfuFakes
		setUp   func(f *dfuFakes)
		failing bool
	}{
		{"disk mode", &dfuFakes{mode: device.ModeDisk, info: late2009}, func(f *dfuFakes) {
			dfuWaitDisk = func(d *device.Device) error { // the iPod's own disk mode
				f.did("wait disk mode")
				p, err := d.Bound.Check(f.list(), device.KindClassic, device.ModeDisk)
				if err == nil {
					d.Bound.Bind(p)
				}
				return err
			}
		}, false},
		{"DFU, back in DFU", &dfuFakes{mode: device.ModeDFU, info: late2009, backInDFU: true}, nil, true},
		{"DFU, no SysInfo", &dfuFakes{mode: device.ModeDFU}, func(*dfuFakes) { sysInfoFromDisk = false }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeDFURestore(t, c.f)
			if c.setUp != nil {
				c.setUp(c.f)
			}
			ui := newStepUI()
			patched := device.DeviceInfo{FireWireGUID: strings.ToLower(testGUID), SerialNumber: "8K1234"}
			recordPatched(ui, patched, "install", "2.0.4", "bt")
			recordPatched(ui, anIPod, "install", "2.0.4", "bt")
			err := Restore(ui, RestoreOptions{})
			if (err != nil) != c.failing || !slices.Contains(c.f.calls, "flash") {
				t.Fatalf("got %v, calls %q\n%s", err, c.f.calls, ui.out)
			}
			if b, ok := KnownBootloader(patched); ok {
				t.Fatalf("still recorded as patched after the restore: %+v", b)
			}
			if _, ok := KnownBootloader(anIPod); !ok {
				t.Fatal("another iPod's record went too")
			}
		})
	}
}
