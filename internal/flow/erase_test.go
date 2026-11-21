// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
)

// fakeData puts f's iPod in disk mode with a firmware partition of 64 MiB
// that the firmware doesn't fit, and content at the start of its disk; the
// calls that would write are recorded in f.calls. views are
// device.CheckDataView's answers after the restart, in order (then nil).
func fakeData(t *testing.T, f *dfuFakes, content diskfmt.Content, views ...error) {
	t.Helper()
	fakeDFURestore(t, f)
	f.info = device.DeviceInfo{FireWireGUID: testGUID, UpdaterFamilyID: 35, Model: "iPod classic (late 2009)",
		Firmware: "2.0.4"}
	saved := []any{dataFwPartFits, dataFwPartRecreate, dataProbe, dataFormat, dataViewCheck, formatWait,
		replugWait}
	t.Cleanup(func() {
		// dataFwPartFits and dfuWaitDisk are fakeDFURestore's to put back.
		dataFwPartRecreate = saved[1].(func(*device.Device, int) (uint32, error))
		dataProbe = saved[2].(func(*device.Device) (diskfmt.Content, error))
		dataFormat = saved[3].(func(*device.Device, diskfmt.FS, func(float64)) (diskfmt.Geometry, error))
		dataViewCheck = saved[4].(func(*device.Device, []byte) error)
		formatWait = saved[5].(time.Duration)
		replugWait = saved[6].(time.Duration)
	})
	formatWait, replugWait = 5*time.Second, 0
	dataFwPartFits = func(*device.Device, int) (uint32, bool, error) { return 65536, false, nil }
	dataFwPartRecreate = func(*device.Device, int) (uint32, error) {
		f.did("re-create")
		return device.DefaultFirmwarePartitionKiB, nil
	}
	dataProbe = func(*device.Device) (diskfmt.Content, error) { return content, nil }
	dataFormat = func(_ *device.Device, fs diskfmt.FS, progress func(float64)) (diskfmt.Geometry, error) {
		f.did("format " + string(fs))
		progress(1)
		return diskfmt.Geometry{Blocks: 1 << 20, BlockSize: 4096}, nil
	}
	dataViewCheck = func(_ *device.Device, head []byte) error {
		if string(head) != string(fakeMSE) {
			t.Errorf("the view is checked against %q", head)
		}
		if len(views) == 0 {
			return nil
		}
		err := views[0]
		views = views[1:]
		return err
	}
	dfuWaitDisk = func(d *device.Device) error {
		f.did("wait disk mode")
		f.list() // a restarting iPod is back by now
		p, err := d.Bound.Check(f.list(), device.KindClassic, device.ModeDisk)
		if err != nil {
			return err
		}
		d.Bound.Bind(p)
		return nil
	}
}

// askUI answers the erase question, and keeps it.
type askUI struct {
	*stepUI
	ok    bool
	fs    diskfmt.FS
	asked []EraseRequest
}

func (u *askUI) ConfirmErase(req EraseRequest) (bool, diskfmt.FS) {
	u.asked = append(u.asked, req)
	return u.ok, u.fs
}

var (
	files     = diskfmt.Content{What: "a DOS partition table"}
	lastFS    = OfferedFilesystems()[len(OfferedFilesystems())-1]
	defaultFS = OfferedFilesystems()[0]
)

// A firmware that doesn't fit, on a disk with files: the user is asked
// before anything is written, and a no writes nothing.
func TestEraseDeclined(t *testing.T) {
	for name, ui := range map[string]UI{"no": &askUI{stepUI: newStepUI()}, "can't ask": newStepUI()} {
		f := &dfuFakes{mode: device.ModeDisk}
		fakeData(t, f, files)
		err := Restore(ui, RestoreOptions{})
		if !errors.Is(err, ErrAborted) || Written(err) {
			t.Fatalf("%s: %v (written %v)", name, err, Written(err))
		}
		for _, say := range []string{"was not confirmed", "back up", stoppedNothing} {
			if !strings.Contains(err.Error(), say) {
				t.Errorf("%s: the error doesn't say %q: %v", name, say, err)
			}
		}
		for _, c := range f.calls {
			if c == "re-create" || c == "flash" || c == "restart" || strings.HasPrefix(c, "format") {
				t.Errorf("%s: %q after a no (%q)", name, c, f.calls)
			}
		}
		if a, ok := ui.(*askUI); ok {
			if len(a.asked) != 1 || !slices.Equal(a.asked[0].Choices, OfferedFilesystems()) ||
				a.asked[0].Kind != AskErase || !strings.Contains(a.asked[0].Text, "ERASES EVERYTHING") ||
				!strings.Contains(a.asked[0].Text, "65536 KiB") || !strings.Contains(a.asked[0].Text, "Back up") {
				t.Errorf("asked %+v", a.asked)
			}
		}
	}
}

// A yes: the partition is re-created, the firmware flashed, and after the
// restart the music partition formatted with the filesystem chosen.
func TestEraseConfirmed(t *testing.T) {
	f := &dfuFakes{mode: device.ModeDisk}
	fakeData(t, f, files)
	ui := &askUI{stepUI: newStepUI(), ok: true, fs: lastFS}
	if err := Restore(ui, RestoreOptions{}); err != nil {
		t.Fatalf("%v\n%s", err, ui.out)
	}
	want := []string{"wait disk mode", "identify", "get MSE 2.0.4", "re-create", "flash", "restart",
		"wait disk mode", "format " + string(lastFS)}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls %q", f.calls)
	}
	if out := ui.out.String(); !strings.Contains(out, "The music partition is formatted: "+lastFS.String()) {
		t.Errorf("doesn't say it is formatted:\n%s", out)
	}
}

// No question: the erase was allowed beforehand (--erase-data), or a blank
// disk's filesystem named (--format). A filesystem asked for is the one
// written.
func TestEraseNotAsked(t *testing.T) {
	blank := diskfmt.Content{Blank: true}
	for _, c := range []struct {
		name    string
		content diskfmt.Content
		erase   Erase
		fs      diskfmt.FS
		say     string
	}{
		{"blank, format", blank, Erase{Format: string(lastFS)}, lastFS, "no files on it to lose"},
		{"blank, allowed", blank, Erase{Allowed: true}, defaultFS, "as you asked"},
		{"allowed", files, Erase{Allowed: true}, defaultFS, "as you allowed"},
	} {
		f := &dfuFakes{mode: device.ModeDisk}
		fakeData(t, f, c.content)
		ui := &askUI{stepUI: newStepUI()}
		if err := Restore(ui, RestoreOptions{Erase: c.erase}); err != nil {
			t.Fatalf("%s: %v\n%s", c.name, err, ui.out)
		}
		if len(ui.asked) != 0 {
			t.Errorf("%s: asked %+v", c.name, ui.asked)
		}
		if !slices.Contains(f.calls, "re-create") || f.calls[len(f.calls)-1] != "format "+string(c.fs) {
			t.Errorf("%s: calls %q", c.name, f.calls)
		}
		if !strings.Contains(ui.out.String(), c.say) {
			t.Errorf("%s: doesn't say %q:\n%s", c.name, c.say, ui.out)
		}
	}
	f := &dfuFakes{mode: device.ModeDisk}
	fakeData(t, f, files)
	err := Restore(newStepUI(), RestoreOptions{Erase: Erase{Allowed: true, Format: "ext4"}})
	if err == nil || Written(err) || slices.Contains(f.calls, "flash") {
		t.Errorf("an unknown filesystem: %v, calls %q", err, f.calls)
	}
}

// A disk with no partition table and no filesystem: the user is asked
// whether to format it, whether or not the firmware fits (it is re-created
// only if it doesn't). A no, or a UI that can't ask, flashes and leaves the
// disk as it is.
func TestBlankDiskFormatAsked(t *testing.T) {
	for _, c := range []struct {
		name   string
		fits   bool
		ui     func() UI
		format bool
	}{
		{"fits, yes", true, func() UI { return &askUI{stepUI: newStepUI(), ok: true, fs: lastFS} }, true},
		{"too small, yes", false, func() UI { return &askUI{stepUI: newStepUI(), ok: true, fs: lastFS} }, true},
		{"fits, no", true, func() UI { return &askUI{stepUI: newStepUI()} }, false},
		{"too small, no", false, func() UI { return &askUI{stepUI: newStepUI()} }, false},
		{"can't ask", true, func() UI { return newStepUI() }, false},
	} {
		f := &dfuFakes{mode: device.ModeDisk}
		fakeData(t, f, diskfmt.Content{Blank: true})
		if c.fits {
			dataFwPartFits = func(*device.Device, int) (uint32, bool, error) {
				return device.DefaultFirmwarePartitionKiB, true, nil
			}
		}
		ui := c.ui()
		if err := Restore(ui, RestoreOptions{}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if a, ok := ui.(*askUI); ok {
			if len(a.asked) != 1 || a.asked[0].Kind != AskFormat || strings.Contains(a.asked[0].Text, "ERASES") ||
				strings.Contains(a.asked[0].Text, "too small") == c.fits {
				t.Errorf("%s: asked %+v", c.name, a.asked)
			}
		}
		if !slices.Contains(f.calls, "flash") || slices.Contains(f.calls, "re-create") == c.fits ||
			slices.Contains(f.calls, "format "+string(lastFS)) != c.format {
			t.Errorf("%s: calls %q", c.name, f.calls)
		}
	}
	// A disk with files and a firmware that fits: nothing is asked or
	// formatted; after the restart the music volume is checked (checkVolume,
	// which waits for disk mode once more).
	f := &dfuFakes{mode: device.ModeDisk}
	fakeData(t, f, files)
	dataFwPartFits = func(*device.Device, int) (uint32, bool, error) { return 196608, true, nil }
	ui := &askUI{stepUI: newStepUI(), ok: true, fs: lastFS}
	if err := Restore(ui, RestoreOptions{}); err != nil || len(ui.asked) != 0 ||
		!slices.Equal(f.calls[len(f.calls)-2:], []string{"restart", "wait disk mode"}) {
		t.Errorf("files, fits: %v, asked %+v, calls %q", err, ui.asked, f.calls)
	}
}

// An iPod that shows its whole disk after the restart is not formatted: the
// user is asked to replug it, and it is formatted once it shows the music
// partition's area.
func TestFormatWaitsForTheRightDisk(t *testing.T) {
	f := &dfuFakes{mode: device.ModeDisk}
	fakeData(t, f, diskfmt.Content{Blank: true}, device.ErrRawDataView)
	ui := newStepUI()
	format := RestoreOptions{Erase: Erase{Format: string(defaultFS)}}
	if err := Restore(ui, format); err != nil {
		t.Fatalf("%v\n%s", err, ui.out)
	}
	n := len(f.calls)
	if n < 3 || !slices.Equal(f.calls[n-3:], []string{"wait disk mode", "wait disk mode", "format " + string(defaultFS)}) {
		t.Errorf("calls %q", f.calls)
	}
	if out := ui.out.String(); !strings.Contains(out, "Unplug the iPod") {
		t.Errorf("doesn't ask for a replug:\n%s", out)
	}

	// It never does: the firmware is flashed, the error says what is left.
	f = &dfuFakes{mode: device.ModeDisk}
	fakeData(t, f, diskfmt.Content{Blank: true}, device.ErrRawDataView, device.ErrRawDataView,
		device.ErrRawDataView, device.ErrRawDataView)
	formatWait = 0
	err := Restore(newStepUI(), format)
	if err == nil || !Written(err) || !strings.Contains(err.Error(), "the firmware is flashed, but the music "+
		"partition is not formatted") || slices.Contains(f.calls, "format "+string(defaultFS)) {
		t.Errorf("%v, calls %q", err, f.calls)
	}
}
