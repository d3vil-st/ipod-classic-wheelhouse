// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"encoding/json"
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

// TestEveryWriteRefusesTwoIPods: with a Classic and a 5.5G connected (as
// on the bench), each command that writes refuses before it touches
// either, naming both; the 5.5G's dry runs too, --disk or not.
func TestEveryWriteRefusesTwoIPods(t *testing.T) {
	f := fakeVideoInstall(t, fiveFiveG)
	onBus(t, []device.AttachedIPod{aClassic, a55G})
	recipe := ppRecipeDir(t, "1.3")
	runs := map[string]func() error{
		"install (step 1)": func() error {
			return stepReadIPod(&state{ui: NewTextUI(&bytes.Buffer{}), bound: newClassic()})
		},
		"update (step 1)": func() error {
			b := newClassic()
			return updateSteps(&state{ui: NewTextUI(&bytes.Buffer{}), dev: newDevice(NewTextUI(&bytes.Buffer{}), b),
				bound: b}, UpdateOptions{})
		},
		"restore": func() error { return Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{}) },
		"restore --fw 1.3 --dry-run": func() error {
			return Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{Firmware: "1.3", DryRun: true})
		},
		"restore --fw 1.3 --disk": func() error {
			return Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{Firmware: "1.3", Disk: "/dev/sdz"})
		},
		"install --fw 1.3 --dry-run": func() error {
			return Run(NewTextUI(&bytes.Buffer{}), Options{Firmware: "1.3", RecipeDir: recipe, DryRun: true})
		},
		"update --fw 1.3 --disk": func() error {
			return Update(NewTextUI(&bytes.Buffer{}), UpdateOptions{Firmware: "1.3", RecipeDir: recipe, Disk: "/dev/sdz"})
		},
	}
	for name, run := range runs {
		err := run()
		if !errors.Is(err, device.ErrSeveralIPods) || !strings.Contains(err.Error(), twoIPods) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if f.read || f.wrote || f.built {
		t.Fatal("touched the 5.5G's disk")
	}
	// Two 5.5Gs: --disk no longer picks one.
	onBus(t, []device.AttachedIPod{a55G, the55G})
	if err := Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{Firmware: "1.3", Disk: "/dev/sdz",
		DryRun: true}); !errors.Is(err, device.ErrSeveralIPods) {
		t.Fatalf("two 5.5Gs, --disk: %v", err)
	}
	// One 5.5G alone: the Classic's paths say what it is.
	onBus(t, []device.AttachedIPod{a55G})
	if err := Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{}); !errors.Is(err, device.ErrIPodVideo) {
		t.Fatalf("a lone 5.5G: %v", err)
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

// TestVideoWriteChecksItsDisk: the 5.5G's disk node, looked up again
// right before the write, must still be the same iPod's.
func TestVideoWriteChecksItsDisk(t *testing.T) {
	f := fakeVideo(t, fiveFiveG)
	findVideoDisks = func() ([]device.VideoDisk, error) {
		return []device.VideoDisk{{Name: "sdz", Node: "/dev/sdz", Serial: "000A2700FFFFFFFF"}}, nil
	}
	err := Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{Firmware: "1.3"})
	if !errors.Is(err, device.ErrOtherIPod) || !strings.Contains(err.Error(), "nothing was written") {
		t.Fatalf("got %v", err)
	}
	if f.wrote {
		t.Fatal("wrote")
	}
	// A second iPod plugged in between the plan and the write.
	f = fakeVideo(t, fiveFiveG)
	onBus(t, []device.AttachedIPod{the55G}, []device.AttachedIPod{the55G}, []device.AttachedIPod{aClassic, the55G})
	err = Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{Firmware: "1.3"})
	if !errors.Is(err, device.ErrSeveralIPods) || f.wrote {
		t.Fatalf("got %v, wrote %v", err, f.wrote)
	}
}

// TestFrontEndJSON: status's list and identify --json's two shapes.
func TestFrontEndJSON(t *testing.T) {
	onBus(t, []device.AttachedIPod{aClassic, a55G, {Kind: device.KindClassic, Mode: device.ModeDFU,
		Serial: "CPID:8702", Port: "3-1"}})
	list, msg := Attached()
	if len(list) != 3 || list[2].Serial != "" || list[0].Serial != aClassic.Serial ||
		msg != "3 iPods are connected (iPod classic 000A270021414D71, iPod with video 000A2700150A0CFA, "+
			"iPod classic in DFU mode): unplug all but the one to work on." {
		t.Fatalf("%+v %q", list, msg)
	}
	saved := []any{findIPodSGs, readSysInfoSG}
	t.Cleanup(func() {
		findIPodSGs = saved[0].(func() []string)
		readSysInfoSG = saved[1].(func(string) (device.DeviceInfo, []byte, error))
	})
	findIPodSGs = func() []string { return []string{"/dev/sg0", "/dev/sg1"} }
	readSysInfoSG = func(node string) (device.DeviceInfo, []byte, error) {
		if node == "/dev/sg0" {
			return device.DeviceInfo{FireWireGUID: a55G.Serial, UpdaterFamilyID: 25,
				Model: device.FamilyFirmware[25].Model}, nil, nil
		}
		return device.DeviceInfo{FireWireGUID: aClassic.Serial, UpdaterFamilyID: 35,
			Model: device.FamilyFirmware[35].Model}, nil, nil
	}
	v, err := IdentifyJSON()
	if !errors.Is(err, device.ErrSeveralIPods) {
		t.Fatalf("err %v", err)
	}
	b, _ := json.Marshal(v)
	var got struct {
		Error string `json:"error"`
		IPods []struct {
			Kind, Mode, Serial, Port, Error string
			IPod                            *struct {
				Model        string `json:"model"`
				FireWireGUID string `json:"firewire_guid"`
			} `json:"ipod"`
		} `json:"ipods"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Error != msg || len(got.IPods) != 3 || got.IPods[0].IPod == nil ||
		got.IPods[0].IPod.FireWireGUID != aClassic.Serial || got.IPods[1].IPod.Model != device.FamilyFirmware[25].Model ||
		got.IPods[2].IPod != nil || got.IPods[2].Error == "" || got.IPods[2].Mode != "dfu" {
		t.Fatalf("%s", b)
	}
	// One iPod: the single shape, as ever.
	// (It reads the real SCSI node, if any: with an iPod plugged into
	// the machine running the tests this succeeds, without one it is the
	// usual {"error": ...}; either way, not the several-iPods form.)
	onBus(t, []device.AttachedIPod{aClassic})
	if v, err := IdentifyJSON(); errors.Is(err, device.ErrSeveralIPods) {
		t.Fatalf("one iPod: %v", err)
	} else if _, several := v.(SeveralJSON); several {
		t.Fatalf("one iPod: the several-iPods form %+v", v)
	}
	// identify, the text: each iPod.
	onBus(t, []device.AttachedIPod{aClassic, a55G})
	savedDisks := findVideoDisks
	t.Cleanup(func() { findVideoDisks = savedDisks })
	findVideoDisks = func() ([]device.VideoDisk, error) { return nil, nil }
	var out bytes.Buffer
	if err := Identify(&out, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{twoIPods + ".", "==> iPod classic 000A270021414D71 (disk mode, USB port 1-2)",
		"model:      " + device.FamilyFirmware[35].Model, "==> iPod with video 000A2700150A0CFA (disk mode, USB port 1-9)",
		"no disk of the iPod with video 000A2700150A0CFA is attached"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in:\n%s", want, out.String())
		}
	}
}
