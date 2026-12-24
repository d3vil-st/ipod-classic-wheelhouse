// SPDX-License-Identifier: GPL-3.0-or-later

//go:build video

package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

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
