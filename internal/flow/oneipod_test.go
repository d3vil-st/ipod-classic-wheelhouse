// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// TestMain: no iPod on the bus unless a test says otherwise, whatever is
// plugged into the machine running the tests.
func TestMain(m *testing.M) {
	listIPods = func() ([]device.AttachedIPod, bool) { return nil, true }
	findIPodSGs = func() []string { return nil }
	os.Exit(m.Run())
}

var (
	aClassic = device.AttachedIPod{Kind: device.KindClassic, Mode: device.ModeDisk,
		Serial: "000A270021414D71", Port: "1-2"}
	aClassicDFU = device.AttachedIPod{Kind: device.KindClassic, Mode: device.ModeDFU, Port: "1-2"}
	a55G        = device.AttachedIPod{Kind: device.KindVideo, Mode: device.ModeDisk,
		Serial: "000A2700150A0CFA", Port: "1-9"}
	anotherClassic = device.AttachedIPod{Kind: device.KindClassic, Mode: device.ModeDisk,
		Serial: "000A27001111AAAA", Port: "1-3"}
)

const twoIPods = "2 iPods are connected (iPod classic 000A270021414D71, iPod with video " +
	"000A2700150A0CFA): unplug all but the one to work on"

// onBus makes listIPods report list (each call: the next list, the last
// one repeated).
func onBus(t *testing.T, lists ...[]device.AttachedIPod) {
	t.Helper()
	saved := listIPods
	t.Cleanup(func() { listIPods = saved })
	n := 0
	listIPods = func() ([]device.AttachedIPod, bool) {
		l := lists[min(n, len(lists)-1)]
		n++
		return l, true
	}
}

// TestRecheckBeforeWrites: right before the bootloader patch and the
// flash, the bound iPod must still be the only one, and the same.
func TestRecheckBeforeWrites(t *testing.T) {
	moved := aClassicDFU
	moved.Port = "1-4"
	bound := func() *device.Binding {
		return &device.Binding{Kind: device.KindClassic, Serial: aClassic.Serial, Port: "1-2"}
	}
	cases := []struct {
		name string
		step func(*state) error
		bus  []device.AttachedIPod
		want error
		msg  string
	}{
		{"bootloader patch: a second iPod", stepInstallONB, []device.AttachedIPod{aClassicDFU, a55G},
			device.ErrSeveralIPods, "2 iPods are connected (iPod classic in DFU mode, iPod with video"},
		{"bootloader patch: DFU on another port", stepInstallONB, []device.AttachedIPod{moved},
			device.ErrOtherIPod, "on USB port 1-4, not on port 1-2"},
		{"flash: a second iPod", stepFlashOSOS, []device.AttachedIPod{aClassic, a55G},
			device.ErrSeveralIPods, "the custom firmware was not flashed"},
		{"flash: another serial", stepFlashOSOS, []device.AttachedIPod{anotherClassic},
			device.ErrOtherIPod, "a different iPod (iPod classic 000A27001111AAAA) appeared: reconnect iPod classic 000A270021414D71"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			onBus(t, c.bus)
			st := &state{ui: NewTextUI(&bytes.Buffer{}), bound: bound(), bundle: []byte("bundle"),
				dev: &device.Device{}}
			err := c.step(st)
			if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("got %v", err)
			}
			if !strings.Contains(err.Error(), "nothing") && !strings.Contains(err.Error(), "not flashed") {
				t.Fatalf("doesn't say nothing was written: %v", err)
			}
			if writing {
				endWrite(st.ui)
				t.Fatal("began the write")
			}
		})
	}
}

// TestReadRestartedChecksTheIPod: the Classic's "Check that it started"
// reads only the iPod it flashed, alone.
func TestReadRestartedChecksTheIPod(t *testing.T) {
	saved := []any{present, readIPodInfo, bootWait, sysInfoFromDisk}
	t.Cleanup(func() {
		present = saved[0].(func() (bool, bool))
		readIPodInfo = saved[1].(func() (device.DeviceInfo, []byte, error))
		bootWait = saved[2].(time.Duration)
		sysInfoFromDisk = saved[3].(bool)
	})
	bootWait = 2 * time.Second
	sysInfoFromDisk = true // the faked read below, on macOS too (it goes over USB there)
	present = func() (bool, bool) { return false, false }
	ours := device.DeviceInfo{UpdaterFamilyID: 35, FireWireGUID: aClassic.Serial, BluewheelProfile: "sysinfo"}
	theirs := ours
	theirs.FireWireGUID = anotherClassic.Serial
	cases := []struct {
		name string
		bus  [][]device.AttachedIPod
		info device.DeviceInfo
		want error
	}{
		{"the same iPod", [][]device.AttachedIPod{nil, {aClassic}}, ours, nil},
		{"another iPod comes back", [][]device.AttachedIPod{nil, {anotherClassic}}, theirs, device.ErrOtherIPod},
		{"a second iPod appears", [][]device.AttachedIPod{nil, {aClassic, a55G}}, ours, device.ErrSeveralIPods},
		{"its SysInfo names another iPod", [][]device.AttachedIPod{{aClassic}}, theirs, device.ErrOtherIPod},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			onBus(t, c.bus...)
			readIPodInfo = func() (device.DeviceInfo, []byte, error) { return c.info, nil, nil }
			b := &device.Binding{Kind: device.KindClassic, Serial: aClassic.Serial, Port: "1-2"}
			info, err := readRestarted(NewTextUI(&bytes.Buffer{}), b)
			if c.want == nil && (err != nil || info.FireWireGUID != aClassic.Serial) {
				t.Fatalf("got %+v, %v", info, err)
			}
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("want %v, got %v", c.want, err)
			}
		})
	}
}

