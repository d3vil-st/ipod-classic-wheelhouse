// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

type fakeVideoDisk struct {
	info    device.DeviceInfo
	infoErr error
	mounted []string
}

func (f fakeVideoDisk) SysInfo() (device.DeviceInfo, error) { return f.info, f.infoErr }
func (f fakeVideoDisk) FirmwarePartition() (string, device.FirmwarePartitionLocation, error) {
	return "/dev/sdz2", device.FirmwarePartitionLocation{Start: 0x8000, Size: 0x10000, Scheme: "apm"}, nil
}
func (f fakeVideoDisk) Mounted() ([]string, error) { return f.mounted, nil }

type videoFakes struct {
	read, wrote bool
	written     []int
	plan        *device.VideoRestorePlan
	planErr     error
	writeErr    error
}

// fakeVideo replaces every device call restoreVideo makes; the cache goes
// to a temporary directory.
func fakeVideo(t *testing.T, disk fakeVideoDisk) *videoFakes {
	t.Helper()
	t.Setenv("WHEELHOUSE_IPSW_CACHE", t.TempDir())
	f := &videoFakes{plan: &device.VideoRestorePlan{Partition: bytes.Repeat([]byte{7}, 0x10000),
		Sectors: []int{0x4000, 0x5000}, Notes: []string{"the osos image is not Apple's 1.3"}}}
	saved := []any{listIPods, openVideoDisk, readPartition, writeSectors, planVideoRestore,
		fetchVideoIPSW, verifyVideoIPSW, loadVideoFirmware, findVideoDisks}
	t.Cleanup(func() {
		listIPods = saved[0].(func() ([]device.AttachedIPod, bool))
		findVideoDisks = saved[8].(func() ([]device.VideoDisk, error))
		openVideoDisk = saved[1].(func(string) (device.VideoDisk, videoDisk, error))
		readPartition = saved[2].(func(string, int64) ([]byte, error))
		writeSectors = saved[3].(func(string, []byte, []int, int, func(float64)) error)
		planVideoRestore = saved[4].(func([]byte, []byte, int, *device.VideoFirmwarePins) (*device.VideoRestorePlan, error))
		fetchVideoIPSW = saved[5].(func(*device.VideoFirmwarePins, string) error)
		verifyVideoIPSW = saved[6].(func(*device.VideoFirmwarePins, string) error)
		loadVideoFirmware = saved[7].(func(*device.VideoFirmwarePins, string) ([]byte, error))
	})
	// The system's own access (UDisks2 in the GUI on Linux; the eject on
	// Windows and macOS) and whether it reads the started build (not on
	// macOS) are faked too: the command line's on Linux, everywhere.
	savedAccess, savedChecks := currentVideoAccess, videoChecksStart
	t.Cleanup(func() { currentVideoAccess, videoChecksStart = savedAccess, savedChecks })
	currentVideoAccess = func() device.VideoAccess { return device.VideoAccess{UserUnmounts: true} }
	videoChecksStart = true
	theDisk := device.VideoDisk{Name: "sdz", Node: "/dev/sdz", Serial: "000A2700TEST/x", SectorSize: 2048}
	listIPods = func() ([]device.AttachedIPod, bool) { return []device.AttachedIPod{the55G}, true }
	findVideoDisks = func() ([]device.VideoDisk, error) { return []device.VideoDisk{theDisk}, nil }
	openVideoDisk = func(string) (device.VideoDisk, videoDisk, error) { return theDisk, disk, nil }
	readPartition = func(string, int64) ([]byte, error) {
		f.read = true
		return make([]byte, 0x10000), nil
	}
	writeSectors = func(node string, data []byte, sectors []int, step int, _ func(float64)) error {
		f.wrote, f.written = true, sectors
		return f.writeErr
	}
	planVideoRestore = func([]byte, []byte, int, *device.VideoFirmwarePins) (*device.VideoRestorePlan, error) {
		return f.plan, f.planErr
	}
	fetchVideoIPSW = func(*device.VideoFirmwarePins, string) error { return nil }
	verifyVideoIPSW = func(*device.VideoFirmwarePins, string) error { return nil }
	loadVideoFirmware = func(*device.VideoFirmwarePins, string) ([]byte, error) { return []byte("apple"), nil }
	return f
}

// the55G is fakeVideo's 5.5G on the bus.
var the55G = device.AttachedIPod{Kind: device.KindVideo, Mode: device.ModeDisk, Serial: "000A2700TEST/x", Port: "1-9"}

var fiveFiveG = fakeVideoDisk{info: device.DeviceInfo{UpdaterFamilyID: 25,
	Model: device.FamilyFirmware[25].Model, Firmware: "1.3"}}

func backups(t *testing.T) []string {
	t.Helper()
	got, _ := filepath.Glob(filepath.Join(os.Getenv("WHEELHOUSE_IPSW_CACHE"), "backup", "*"))
	return got
}

func TestRestoreVideoWrites(t *testing.T) {
	f := fakeVideo(t, fiveFiveG)
	var out bytes.Buffer
	err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3"})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !f.wrote || len(f.written) != 2 {
		t.Fatalf("wrote %v %v", f.wrote, f.written)
	}
	b := backups(t)
	if len(b) != 2 || !strings.HasSuffix(b[0], "000A2700TEST_x-first.bin") ||
		!strings.HasSuffix(b[1], "000A2700TEST_x-last.bin") {
		t.Fatalf("backups: %v", b)
	}
	if !strings.Contains(out.String(), "not Apple's 1.3") || !strings.Contains(out.String(), "backed up in") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestRestoreVideoGates(t *testing.T) {
	cases := []struct {
		name    string
		disk    fakeVideoDisk
		opts    RestoreOptions
		setup   func(*videoFakes)
		errHas  string // "" = no error
		mayRead bool
	}{
		{"dry run", fiveFiveG, RestoreOptions{Firmware: "1.3", DryRun: true}, nil, "", true},
		{"a family without Apple's 1.3", fakeVideoDisk{info: device.DeviceInfo{UpdaterFamilyID: 12}},
			RestoreOptions{Firmware: "1.3"}, nil, "UpdaterFamilyID 12", false},
		{"a Classic answering", fakeVideoDisk{info: device.DeviceInfo{UpdaterFamilyID: 35}},
			RestoreOptions{Firmware: "1.3"}, nil, "UpdaterFamilyID 35", false},
		{"mounted", fakeVideoDisk{info: fiveFiveG.info, mounted: []string{"/dev/sdz3 on /mnt"}},
			RestoreOptions{Firmware: "1.3"}, nil, "unmount", false},
		{"--pins", fiveFiveG, RestoreOptions{Firmware: "1.3", PinsFile: "x.json"},
			nil, "--pins", false},
		{"plan refuses", fiveFiveG, RestoreOptions{Firmware: "1.3"},
			func(f *videoFakes) { f.planErr = errors.New("aupd is not 1.3's") }, "nothing was written", true},
		{"already stock", fiveFiveG, RestoreOptions{Firmware: "1.3"},
			func(f *videoFakes) { f.plan = &device.VideoRestorePlan{} }, "", true},
		{"no SysInfo: partition checks decide", fakeVideoDisk{infoErr: errors.New("no sg")},
			RestoreOptions{Firmware: "1.3", DryRun: true}, nil, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := fakeVideo(t, c.disk)
			if c.setup != nil {
				c.setup(f)
			}
			var out bytes.Buffer
			err := Restore(NewTextUI(&out), c.opts)
			if c.errHas == "" && err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if c.errHas != "" && (err == nil || !strings.Contains(err.Error(), c.errHas)) {
				t.Fatalf("want error containing %q, got %v", c.errHas, err)
			}
			if f.wrote || len(backups(t)) != 0 {
				t.Fatalf("wrote %v, backups %v", f.wrote, backups(t))
			}
			if f.read && !c.mayRead {
				t.Fatal("read the partition before refusing")
			}
		})
	}
}

func TestRestoreVideoWriteFailureSaysHowToUndo(t *testing.T) {
	f := fakeVideo(t, fiveFiveG)
	f.writeErr = errors.New("read-back differs at 0x5000")
	err := Restore(NewTextUI(&bytes.Buffer{}), RestoreOptions{Firmware: "1.3"})
	if err == nil || !strings.Contains(err.Error(), "dd if=") || !strings.Contains(err.Error(), "-last.bin") {
		t.Fatalf("got %v", err)
	}
}

// TestClassicPathsRefuseIPodVideo: with an iPod with video connected, the
// Classic restore (what the GUIs run) and the install's first step refuse
// at once, saying what it is, without opening USB; a 5.5G's SysInfo makes
// ProfilesFor and the JSON for front ends say the same.
func TestClassicPathsRefuseIPodVideo(t *testing.T) {
	f := fakeVideo(t, fiveFiveG)
	for name, opts := range map[string]RestoreOptions{
		"GUI restore":       {},
		"restore --fw":      {Firmware: "2.0.4"},
		"restore --dry-run": {DryRun: true},
	} {
		err := Restore(NewTextUI(&bytes.Buffer{}), opts)
		if err == nil || (name != "restore --dry-run" && !errors.Is(err, device.ErrIPodVideo)) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
	if err := stepReadIPod(&state{ui: NewTextUI(&bytes.Buffer{})}); !errors.Is(err, device.ErrIPodVideo) {
		t.Fatalf("install step 1: got %v", err)
	}
	if f.read || f.wrote {
		t.Fatal("touched the disk")
	}

	if _, _, err := ProfilesFor(fiveFiveG.info); !errors.Is(err, device.ErrIPodVideo) {
		t.Fatalf("ProfilesFor: %v", err)
	}
	j := DeviceToJSON(fiveFiveG.info)
	if j.Supported || j.Platform != "pp502x" || !strings.Contains(j.SupportNote, "restore --fw 1.3") {
		t.Fatalf("DeviceToJSON: %+v", j)
	}
	if back := DeviceFromJSON(j); back.Platform() != device.PlatformPP502x {
		t.Fatal("the platform does not survive the JSON round trip")
	}
}

// TestVideoRunningBuild: a 5.5G on a build with sysinfo names it in
// identify (text and JSON) and gets the update check, and is never taken
// for an iPod with the Classic's patched bootloader.
func TestVideoRunningBuild(t *testing.T) {
	running := fiveFiveG.info
	running.BluewheelProfile, running.BluewheelVersion = "clicker+sysinfo", "v0.0.1+dev-aaaaaaa"
	running.BluewheelCommit = "aaaaaaa"
	if b, ok := KnownBootloader(running); ok {
		t.Fatalf("a 5.5G counted as having the patched bootloader: %+v", b)
	}
	d := DeviceToJSON(running)
	if d.BootloaderPatched || d.RunningProfile != "clicker+sysinfo" || !d.RunningDevelopment ||
		d.RunningCommit != "aaaaaaa" || d.RunningVersion != "v0.0.1+dev-aaaaaaa" || d.Platform != "pp502x" {
		t.Fatalf("JSON: %+v", d)
	}
	var out bytes.Buffer
	printVideoBuild(&out, running)
	if !strings.Contains(out.String(), "custom fw:  clicker+sysinfo (bluewheel v0.0.1+dev-aaaaaaa, a development build)") {
		t.Fatalf("output:\n%s", out.String())
	}
	out.Reset()
	printVideoBuild(&out, fiveFiveG.info)
	if out.Len() != 0 {
		t.Fatalf("Apple's firmware: %q", out.String())
	}
	// Against this build's embedded 1.3 recipes, when it has them.
	lr, err := bundle.LoadEmbedded("1.3", "clicker+sysinfo")
	if err != nil {
		t.Skip("no embedded 1.3 clicker+sysinfo recipe in this build")
	}
	if st := CheckBuild(running, "1.3"); st.Update != "different" || st.Available != lr.Version {
		t.Fatalf("a development build: %+v", st)
	}
	running.BluewheelVersion = lr.Version
	running.BluewheelCommit, _ = bundle.DevCommit(lr.Version)
	out.Reset()
	printVideoBuild(&out, running)
	st := CheckBuild(running, "1.3")
	if !bundle.IsRelease(lr.Version) { // embedded with RECIPES_ALLOW_DEV_BLUEWHEEL: never current
		if st.Update != "different" {
			t.Fatalf("the same development build: %+v", st)
		}
		return
	}
	if st.Update != "current" || !strings.Contains(out.String(), "update:     none") {
		t.Fatalf("the same build: %+v\n%s", st, out.String())
	}
}

// mountedDisk is a fake 5.5G whose disk is mounted until unmounted.
type mountedDisk struct {
	fakeVideoDisk
	mounts *[]string
}

func (d mountedDisk) Mounted() ([]string, error) { return *d.mounts, nil }

// withVideoAccess makes the flows reach the 5.5G as the GUI does (device
// UseUDisksForVideo), with fakes.
func withVideoAccess(t *testing.T, a device.VideoAccess) {
	t.Helper()
	saved := currentVideoAccess
	t.Cleanup(func() { currentVideoAccess = saved })
	currentVideoAccess = func() device.VideoAccess { return a }
}

// The GUI's access: the music volume is unmounted rather than refused, and
// the iPod ejected after the restore (it restarts into Apple's firmware).
func TestRestoreVideoUnmountsAndEjects(t *testing.T) {
	mounts := []string{"/dev/sdz3 on /run/media/u/iPod"}
	f := fakeVideo(t, fiveFiveG)
	disk := mountedDisk{fiveFiveG, &mounts}
	openVideoDisk = func(string) (device.VideoDisk, videoDisk, error) {
		return device.VideoDisk{Name: "sdz", Node: "/dev/sdz", Serial: "000A2700TEST/x", SectorSize: 2048}, disk, nil
	}
	var unmounted, ejected string
	withVideoAccess(t, device.VideoAccess{
		Unmount:  func(d string) error { unmounted, mounts = d, nil; return nil },
		PowerOff: func(d string) error { ejected = d; return nil },
	})
	var out bytes.Buffer
	if err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3"}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if unmounted != "/dev/sdz" || ejected != "/dev/sdz" || !f.wrote {
		t.Fatalf("unmounted %q, ejected %q, wrote %v", unmounted, ejected, f.wrote)
	}
	for _, want := range []string{"Unmounting the iPod's disk", "restarts into Apple's firmware"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "unmount its disk without ejecting") {
		t.Fatalf("asked the user to unmount:\n%s", out.String())
	}
}

// An unmount that fails (refused, or still busy) writes nothing.
func TestRestoreVideoUnmountFails(t *testing.T) {
	mounts := []string{"/dev/sdz3 on /run/media/u/iPod"}
	f := fakeVideo(t, fiveFiveG)
	disk := mountedDisk{fiveFiveG, &mounts}
	openVideoDisk = func(string) (device.VideoDisk, videoDisk, error) {
		return device.VideoDisk{Name: "sdz", Node: "/dev/sdz", Serial: "000A2700TEST/x", SectorSize: 2048}, disk, nil
	}
	withVideoAccess(t, device.VideoAccess{
		Unmount: func(string) error { return errors.New("target is busy") },
	})
	var out bytes.Buffer
	err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3"})
	if err == nil || !strings.Contains(err.Error(), "busy") || f.read || f.wrote {
		t.Fatalf("err %v, read %v, wrote %v", err, f.read, f.wrote)
	}
	// Unmounted, but still mounted (another program remounted it): refused.
	withVideoAccess(t, device.VideoAccess{Unmount: func(string) error { return nil }})
	if err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3"}); err == nil ||
		!strings.Contains(err.Error(), "unmount the iPod's disk first") || f.wrote {
		t.Fatalf("still mounted: err %v, wrote %v", err, f.wrote)
	}
}

// macOS's access: the music volume stays mounted for the check (a dry run
// leaves it so) and is unmounted right before the write, tried again when
// something uses it; when it can't be, nothing is written.
func TestRestoreVideoUnmountsToWrite(t *testing.T) {
	f := fakeVideo(t, fiveFiveG)
	retry, poll := videoEjectRetry, videoPoll
	t.Cleanup(func() { videoEjectRetry, videoPoll = retry, poll })
	videoEjectRetry, videoPoll = time.Minute, time.Millisecond
	tries := 0
	withVideoAccess(t, device.VideoAccess{
		UnmountToWrite: func(d string) error {
			if d != "/dev/sdz" || !f.read || f.wrote {
				t.Fatalf("unmount of %s, read %v, wrote %v", d, f.read, f.wrote)
			}
			if tries++; tries == 1 {
				return errors.New("dissented by PID 1 (mds)")
			}
			return nil
		},
		PowerOff: func(string) error { return nil },
	})
	var out bytes.Buffer
	if err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3", DryRun: true}); err != nil || tries != 0 || f.wrote {
		t.Fatalf("dry run: %v, %d unmounts, wrote %v", err, tries, f.wrote)
	}
	if err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3"}); err != nil || tries != 2 || !f.wrote {
		t.Fatalf("%v, %d unmounts, wrote %v\n%s", err, tries, f.wrote, out.String())
	}
	if strings.Contains(out.String(), "unmount its disk without ejecting") {
		t.Fatalf("asked the user to unmount:\n%s", out.String())
	}
	f.wrote, videoEjectRetry = false, 0
	withVideoAccess(t, device.VideoAccess{UnmountToWrite: func(string) error { return errors.New("busy") }})
	err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3"})
	if err == nil || !strings.Contains(err.Error(), "nothing was written") || !strings.Contains(err.Error(), "busy") || f.wrote {
		t.Fatalf("a failed unmount: %v, wrote %v", err, f.wrote)
	}
}

// Only the command line on Linux has the user unmount the disk: not Windows
// (nothing is unmounted), macOS or the GUI.
func TestVideoAsksToUnmount(t *testing.T) {
	fakeVideo(t, fiveFiveG)
	for _, ask := range []bool{true, false} {
		withVideoAccess(t, device.VideoAccess{UserUnmounts: ask})
		var out bytes.Buffer
		if err := Restore(NewTextUI(&out), RestoreOptions{Firmware: "1.3", DryRun: true}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), "unmount its disk without ejecting"); got != ask {
			t.Fatalf("asked to unmount %v, want %v:\n%s", got, ask, out.String())
		}
	}
}

// An eject that fails falls back to asking the user.
func TestEjectVideoFallsBack(t *testing.T) {
	target := ejectable(t)
	videoEjectRetry = 20 * time.Millisecond
	withVideoAccess(t, device.VideoAccess{PowerOff: func(string) error { return errors.New("busy") }})
	var out bytes.Buffer
	if ejectVideo(NewTextUI(&out), target, "the new firmware") ||
		!strings.Contains(out.String(), "couldn't eject the iPod (busy)") ||
		!strings.Contains(out.String(), "your file manager's Eject") {
		t.Fatalf("eject failure not reported:\n%s", out.String())
	}
	withVideoAccess(t, device.VideoAccess{})
	if ejectVideo(NewTextUI(&out), target, "the new firmware") {
		t.Fatal("ejected without a way to")
	}
	// Refused by the user: the password is not asked for again.
	tries := 0
	videoEjectRetry = time.Minute
	withVideoAccess(t, device.VideoAccess{PowerOff: func(string) error { tries++; return device.ErrUDisksDenied }})
	if ejectVideo(NewTextUI(&out), target, "the new firmware") || tries != 1 {
		t.Fatalf("%d tries after a refusal", tries)
	}
}

// ejectable is an attached iPod with video to eject, with quick tries.
func ejectable(t *testing.T) *videoTarget {
	t.Helper()
	disk := device.VideoDisk{Node: "/dev/sdz", Serial: "000A2700TEST"}
	find, retry, poll := findVideoDisks, videoEjectRetry, videoPoll
	t.Cleanup(func() { findVideoDisks, videoEjectRetry, videoPoll = find, retry, poll })
	findVideoDisks = func() ([]device.VideoDisk, error) { return []device.VideoDisk{disk}, nil }
	videoPoll = time.Millisecond
	return &videoTarget{v: disk}
}

// The desktop mounts the music volume again after the write, some time
// before or after the first try: every try unmounts it, then ejects.
func TestEjectVideoUnmountsAgain(t *testing.T) {
	target := ejectable(t)
	mounted, unmounts, tries := true, 0, 0
	withVideoAccess(t, device.VideoAccess{
		Unmount: func(string) error { unmounts++; mounted = false; return nil },
		PowerOff: func(string) error {
			if tries++; tries == 1 {
				mounted = true // the automount comes between the two
			}
			if mounted {
				return errors.New("The drive in use: Device /dev/sdz3 is mounted")
			}
			return nil
		},
	})
	var out bytes.Buffer
	if !ejectVideo(NewTextUI(&out), target, "the new firmware") || unmounts != 2 || tries != 2 {
		t.Fatalf("%d unmounts, %d tries:\n%s", unmounts, tries, out.String())
	}
	if strings.Contains(out.String(), "couldn't eject") {
		t.Fatalf("a failed try was reported:\n%s", out.String())
	}
	// Gone after a failed try (the user ejected it): done.
	withVideoAccess(t, device.VideoAccess{PowerOff: func(string) error {
		findVideoDisks = func() ([]device.VideoDisk, error) { return nil, nil }
		return errors.New("no such drive")
	}})
	if !ejectVideo(NewTextUI(&out), target, "the new firmware") {
		t.Fatal("an iPod that left counts as not ejected")
	}
}
