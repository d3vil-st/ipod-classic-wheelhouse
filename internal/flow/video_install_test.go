// SPDX-License-Identifier: GPL-3.0-or-later

//go:build video

package flow

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// ppRecipeDir writes a minimal iPod with video recipe (no Settings rows,
// no rsrc_add) for the install's flow tests; buildVideoFirmware is faked,
// so it is only loaded.
func ppRecipeDir(t *testing.T, fw string) string {
	t.Helper()
	return ppRecipeDirNamed(t, fw, "clicker", "v-test")
}

// ppRecipeDirNamed is ppRecipeDir of a profile and bluewheel version: a
// profile with sysinfo is a build the iPod names (its Bluewheel key) once
// it runs.
func ppRecipeDirNamed(t *testing.T, fw, profile, version string) string {
	t.Helper()
	dir := t.TempDir()
	payload := []byte("our payload, 32 bytes long......")
	sum := sha256.Sum256(payload)
	pin := strings.Repeat("ab", 32)
	doc := fmt.Sprintf(`{"schema": %q, "firmware": %q, "profile": %q,
	"description": "Settings > Clicker", "bluewheel_version": %q, "family": "pp502x",
	"load_offset": 0, "runtime_base": 0, "image_limit": 7563264, "image_step": 2048,
	"payload": {"blob": "payload.bin", "size": 32, "sha256": %q, "file_offset": 7559376,
		"reservation": 3888, "start": 7559376, "end": 7559408, "upto": 7559408},
	"hooks": [], "stamp_hash": true,
	"inputs": {"osos_sha256": %q, "rsrc_sha256": %q},
	"goldens": {"patched_osos_sha256": %q, "patched_rsrc_sha256": %q}}`,
		bundle.PPRecipeSchemaV1, fw, profile, version, hex.EncodeToString(sum[:]), pin, pin, pin, pin)
	if err := os.WriteFile(filepath.Join(dir, "recipe.json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "payload.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

type installFakes struct {
	*videoFakes
	built    bool
	buildErr error
}

// fakeVideoInstall is fakeVideo plus the install's own calls: the build
// (bundle.ApplyPP and the custom file) and its plan.
func fakeVideoInstall(t *testing.T, disk fakeVideoDisk) *installFakes {
	t.Helper()
	f := &installFakes{videoFakes: fakeVideo(t, disk)}
	savedPlan, savedBuild := planVideoInstall, buildVideoFirmware
	t.Cleanup(func() { planVideoInstall, buildVideoFirmware = savedPlan, savedBuild })
	buildVideoFirmware = func(lr *bundle.LoadedRecipe, apple []byte, pins *device.VideoFirmwarePins) (*bundle.PPResult, error) {
		f.built = true
		if f.buildErr != nil {
			return nil, f.buildErr
		}
		return &bundle.PPResult{Osos: []byte("custom osos"), Rsrc: []byte("custom rsrc")}, nil
	}
	planVideoInstall = func(current, apple, osos, rsrc, store []byte, sector int, pins *device.VideoFirmwarePins) (*device.VideoRestorePlan, error) {
		if string(osos) != "custom osos" || string(rsrc) != "custom rsrc" || string(apple) != "apple" || sector != 2048 {
			t.Errorf("planned %q, %q from %q, %d-byte sectors", osos, rsrc, apple, sector)
		}
		return f.plan, f.planErr
	}
	return f
}

func TestInstallVideoWrites(t *testing.T) {
	f := fakeVideoInstall(t, fiveFiveG)
	var out bytes.Buffer
	err := Run(NewTextUI(&out), Options{Firmware: "1.3", RecipeDir: ppRecipeDir(t, "1.3")})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !f.built || !f.wrote || len(f.written) != 2 || len(backups(t)) != 2 {
		t.Fatalf("built %v wrote %v %v, backups %v", f.built, f.wrote, f.written, backups(t))
	}
	for _, want := range []string{"Custom firmware built and checked", "restore --fw 1.3", "backed up in"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in the output:\n%s", want, out.String())
		}
	}
	// update --fw 1.3 is the same install.
	f = fakeVideoInstall(t, fiveFiveG)
	if err := Update(NewTextUI(&bytes.Buffer{}), UpdateOptions{Firmware: "1.3",
		RecipeDir: ppRecipeDir(t, "1.3")}); err != nil || !f.wrote {
		t.Fatalf("update --fw 1.3: %v, wrote %v", err, f.wrote)
	}
}

func TestInstallVideoGates(t *testing.T) {
	ok := func(t *testing.T) string { return ppRecipeDir(t, "1.3") }
	cases := []struct {
		name     string
		disk     fakeVideoDisk
		opts     func(t *testing.T) Options
		setup    func(*installFakes)
		errHas   string // "" = no error
		mayRead  bool
		mayBuild bool
	}{
		{"dry run", fiveFiveG, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ok(t), DryRun: true}
		}, nil, "", true, true},
		{"no recipe there", fiveFiveG, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: t.TempDir()}
		}, nil, "recipe", false, false},
		{"a recipe for another firmware", fiveFiveG, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ppRecipeDir(t, "1.4")}
		}, nil, "not 1.3", false, false},
		{"a family without Apple's 1.3", fakeVideoDisk{info: device.DeviceInfo{UpdaterFamilyID: 12}}, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ok(t)}
		}, nil, "UpdaterFamilyID 12", false, false},
		{"mounted", fakeVideoDisk{info: fiveFiveG.info, mounted: []string{"/dev/sdz3 on /mnt"}}, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ok(t)}
		}, nil, "unmount", false, false},
		{"the build refuses", fiveFiveG, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ok(t)}
		}, func(f *installFakes) { f.buildErr = errors.New("custom osos sha256 = 00; recipe pins ab") },
			"nothing was written", false, true},
		{"the plan refuses", fiveFiveG, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ok(t)}
		}, func(f *installFakes) { f.planErr = errors.New("aupd is not 1.3's") }, "nothing was written", true, true},
		{"already this build", fiveFiveG, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ok(t)}
		}, func(f *installFakes) { f.plan = &device.VideoRestorePlan{} }, "", true, true},
		{"no SysInfo: partition checks decide", fakeVideoDisk{infoErr: errors.New("no sg")}, func(t *testing.T) Options {
			return Options{Firmware: "1.3", RecipeDir: ok(t), DryRun: true}
		}, nil, "", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := fakeVideoInstall(t, c.disk)
			if c.setup != nil {
				c.setup(f)
			}
			var out bytes.Buffer
			err := Run(NewTextUI(&out), c.opts(t))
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
			if f.built && !c.mayBuild {
				t.Fatal("built before refusing")
			}
		})
	}
}

// TestVideoOptionsAreVideoOnly: --disk / --ipsw / --dry-run on a Classic
// install or update fail before anything, and update --fw 1.3 refuses the
// Classic's bootloader options.
func TestVideoOptionsAreVideoOnly(t *testing.T) {
	f := fakeVideoInstall(t, fiveFiveG)
	for name, err := range map[string]error{
		"install --dry-run": Run(NewTextUI(&bytes.Buffer{}), Options{DryRun: true}),
		"install --disk":    Run(NewTextUI(&bytes.Buffer{}), Options{Firmware: "2.0.4", Disk: "/dev/sdz"}),
		"update --ipsw":     Update(NewTextUI(&bytes.Buffer{}), UpdateOptions{IPSW: "x.ipsw"}),
		"update --freebooted --fw 1.3": Update(NewTextUI(&bytes.Buffer{}),
			UpdateOptions{Firmware: "1.3", Freebooted: true}),
		"flash-osos --fw 1.3": FlashOSOS(NewTextUI(&bytes.Buffer{}), FlashOSOSOptions{Firmware: "1.3"}),
	} {
		if err == nil || !strings.Contains(err.Error(), "1.3") {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if f.read || f.wrote || f.built {
		t.Fatal("touched the disk")
	}
}

// TestInstallVideoFromIPSW (WHEELHOUSE_VIDEO_IPSW=<iPod_25.1.3.ipsw>,
// WHEELHOUSE_TEST_RECIPES_13=<a bluewheel 1.3 recipe dir, built with the
// firmware>): `install --fw 1.3 --recipe <dir>` end to end on the real
// IPSW, the real applier and planner, over a fake 5.5G whose firmware
// partition holds Apple's 1.3 (160 MiB); the write is captured. It writes
// only the directory and osos/rsrc sectors, and the partition it leaves
// holds the build's osos and rsrc.
func TestInstallVideoFromIPSW(t *testing.T) {
	ipsw, dir := os.Getenv("WHEELHOUSE_VIDEO_IPSW"), os.Getenv("WHEELHOUSE_TEST_RECIPES_13")
	if ipsw == "" || dir == "" {
		t.Skip("set WHEELHOUSE_VIDEO_IPSW and WHEELHOUSE_TEST_RECIPES_13 (one recipe dir)")
	}
	f := fakeVideo(t, fiveFiveG)
	loadVideoFirmware, verifyVideoIPSW = device.LoadVideoFirmware, device.VerifyVideoIPSW
	planVideoRestore = device.PlanVideoRestore
	pins := device.Video13
	apple, err := device.LoadVideoFirmware(&pins, ipsw)
	if err != nil {
		t.Fatal(err)
	}
	stock := make([]byte, 160<<20)
	copy(stock, apple)
	readPartition = func(string, int64) ([]byte, error) { return bytes.Clone(stock), nil }
	var after []byte
	writeSectors = func(node string, data []byte, sectors []int, step int, _ func(float64)) error {
		f.wrote, f.written, after = true, sectors, data
		return nil
	}
	lr, err := bundle.LoadRecipeDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The restart: the 5.5G comes back running the build (its sysinfo key).
	commit, _ := bundle.DevCommit(lr.Version)
	r := fakeRestart{stay: 1, gone: 1, info: device.DeviceInfo{UpdaterFamilyID: 25,
		BluewheelProfile: lr.Profile, BluewheelVersion: lr.Version, BluewheelCommit: commit}}
	r.install(t)
	var out bytes.Buffer
	if err := Run(NewTextUI(&out), Options{Firmware: "1.3", RecipeDir: dir, IPSW: ipsw}); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, s := range f.written {
		if s < 0x4000 || s >= 0xc3c000 {
			t.Fatalf("wrote sector %#x", s)
		}
	}
	if namesItself(lr) && !strings.Contains(out.String(), "runs the new custom firmware") {
		t.Fatalf("no check that it started:\n%s", out.String())
	}
	p, err := device.ParseVideoPartition(after)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"osos": lr.PatchedOsosSHA256, "rsrc": lr.PatchedRsrcSHA256} {
		b, _ := p.ImageBytes(name, 0x800)
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want {
			t.Fatalf("the written %s is not the recipe's golden", name)
		}
	}
	sum := sha256.Sum256(after)
	t.Logf("%s: %d sectors written; partition sha256 %x\n%s", lr.Profile, len(f.written), sum, out.String())
}

// fakeRestart stands in for the 5.5G's restart after the write: once it
// is written, the iPod stays on the bus for `stay` looks, is gone for
// `gone` more, then is back (gone < 0: never), answering SysInfo with info
// (or infoErr). abortAt, when > 0, asks the flow to stop at that look.
// backAs: what comes back is another 5.5G, of that serial; plugged: from
// the first look on, a second iPod is connected too.
type fakeRestart struct {
	stay, gone, abortAt int
	info                device.DeviceInfo
	infoErr             error
	backAs              string
	plugged             bool
	looks, reads        int
	written, here       bool
}

func (r *fakeRestart) install(t *testing.T) {
	t.Helper()
	saved := []any{findVideoDisks, videoDiskSysInfo, videoEjectWait, videoBootWait, videoPoll, listIPods, writeSectors}
	t.Cleanup(func() {
		findVideoDisks = saved[0].(func() ([]device.VideoDisk, error))
		videoDiskSysInfo = saved[1].(func(device.VideoDisk) (device.DeviceInfo, error))
		videoEjectWait, videoBootWait, videoPoll = saved[2].(time.Duration), saved[3].(time.Duration), saved[4].(time.Duration)
		listIPods = saved[5].(func() ([]device.AttachedIPod, bool))
		writeSectors = saved[6].(func(string, []byte, []int, int, func(float64)) error)
		device.ResetAbort()
	})
	videoEjectWait, videoBootWait, videoPoll = 300*time.Millisecond, 300*time.Millisecond, time.Millisecond
	disk := device.VideoDisk{Name: "sdy", Node: "/dev/sdy", Serial: "000A2700TEST/x", SectorSize: 2048}
	write := writeSectors
	writeSectors = func(node string, data []byte, sectors []int, step int, p func(float64)) error {
		r.written = true
		return write(node, data, sectors, step, p)
	}
	r.here = true
	listIPods = func() ([]device.AttachedIPod, bool) {
		if !r.written {
			return []device.AttachedIPod{the55G}, true
		}
		r.looks++
		if r.abortAt > 0 && r.looks == r.abortAt {
			device.RequestAbort()
		}
		r.here = r.looks <= r.stay || (r.gone >= 0 && r.looks > r.stay+r.gone)
		var list []device.AttachedIPod
		if r.here {
			ours := the55G
			if r.backAs != "" && r.looks > r.stay {
				ours.Serial = r.backAs
			}
			list = append(list, ours)
		}
		if r.plugged { // on port 1-2: listed first
			list = append([]device.AttachedIPod{{Kind: device.KindClassic, Mode: device.ModeDisk,
				Serial: "000A270021414D71", Port: "1-2"}}, list...)
		}
		return list, true
	}
	findVideoDisks = func() ([]device.VideoDisk, error) {
		if !r.here {
			return nil, nil
		}
		d := disk
		if r.backAs != "" && r.looks > r.stay {
			d.Serial = r.backAs
		}
		return []device.VideoDisk{d}, nil
	}
	videoDiskSysInfo = func(v device.VideoDisk) (device.DeviceInfo, error) {
		if v.Serial != disk.Serial {
			t.Errorf("read the SysInfo of %s", v.Serial)
		}
		r.reads++
		return r.info, r.infoErr
	}
}

// TestInstallVideoChecksItStarted: after the write, a build with sysinfo
// waits for the 5.5G to restart and come back, and checks it reports the
// build just written; every other outcome is a clear error, and a stop
// says the firmware is written.
func TestInstallVideoChecksItStarted(t *testing.T) {
	const version = "v0.1.2+dev-1b4e264" // a development build: its commit counts
	ours := device.DeviceInfo{UpdaterFamilyID: 25, BluewheelProfile: "clicker+sysinfo",
		BluewheelVersion: version, BluewheelCommit: "1b4e264"}
	other := ours
	other.BluewheelVersion, other.BluewheelCommit = "v0.1.2+dev-fedcba9", "fedcba9"
	dirty := ours
	dirty.BluewheelVersion, dirty.BluewheelCommit = version+"-dirty", "1b4e264-dirty"
	features := ours
	features.BluewheelProfile = "sysinfo"
	cases := []struct {
		name    string
		restart fakeRestart
		errHas  []string // nil = success
		aborted bool
	}{
		{"the flashed build", fakeRestart{stay: 3, gone: 3, info: ours}, nil, false},
		{"back on Apple's firmware", fakeRestart{stay: 1, gone: 1, info: device.DeviceInfo{UpdaterFamilyID: 25}},
			[]string{"Apple's firmware", "restore --fw 1.3"}, false},
		{"another build", fakeRestart{stay: 1, gone: 1, info: other}, []string{"another build", "fedcba9"}, false},
		{"the same commit, dirty", fakeRestart{stay: 1, gone: 1, info: dirty}, []string{"another build", "1b4e264-dirty"}, false},
		{"other features", fakeRestart{stay: 1, gone: 1, info: features}, []string{"another build", "sysinfo, bluewheel"}, false},
		{"never ejected", fakeRestart{stay: 1 << 30}, []string{"wasn't ejected", "identify"}, false},
		{"never back", fakeRestart{stay: 1, gone: -1}, []string{"didn't come back", "restore --fw 1.3"}, false},
		{"SysInfo unreadable", fakeRestart{stay: 1, gone: 1, infoErr: errors.New("no SCSI generic node")},
			[]string{"can't be read", "no SCSI generic node"}, false},
		{"stopped while waiting", fakeRestart{stay: 1 << 30, abortAt: 2}, []string{"written", "identify"}, true},
		{"another 5.5G comes back", fakeRestart{stay: 1, gone: 1, info: ours, backAs: "000A2700FFFFFFFF"},
			[]string{"a different iPod (iPod with video 000A2700FFFFFFFF) appeared: reconnect iPod with video 000A2700TEST/x",
				"written", "identify"}, false},
		{"a second iPod is plugged in", fakeRestart{stay: 1, gone: 1, info: ours, plugged: true},
			[]string{"2 iPods are connected (iPod classic 000A270021414D71, iPod with video 000A2700TEST/x)",
				"written"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := fakeVideoInstall(t, fiveFiveG)
			r := c.restart
			r.install(t)
			var out bytes.Buffer
			err := Run(NewTextUI(&out), Options{Firmware: "1.3",
				RecipeDir: ppRecipeDirNamed(t, "1.3", "clicker+sysinfo", version)})
			if !f.wrote {
				t.Fatal("not written")
			}
			if !strings.Contains(out.String(), "Eject the iPod now") {
				t.Fatalf("no eject instruction:\n%s", out.String())
			}
			if c.errHas == nil {
				if err != nil {
					t.Fatalf("%v\n%s", err, out.String())
				}
				if !strings.Contains(out.String(), "runs the new custom firmware") {
					t.Fatalf("output:\n%s", out.String())
				}
				return
			}
			if err == nil {
				t.Fatalf("no error\n%s", out.String())
			}
			for _, want := range c.errHas {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("want %q in %v", want, err)
				}
			}
			if errors.Is(err, ErrAborted) != c.aborted {
				t.Fatalf("aborted = %v: %v", errors.Is(err, ErrAborted), err)
			}
		})
	}
	// Without sysinfo: no wait, the user is asked to look.
	f := fakeVideoInstall(t, fiveFiveG)
	r := fakeRestart{stay: 1 << 30}
	r.install(t)
	var out bytes.Buffer
	if err := Run(NewTextUI(&out), Options{Firmware: "1.3", RecipeDir: ppRecipeDir(t, "1.3")}); err != nil ||
		!f.wrote || r.looks != 0 || !strings.Contains(out.String(), "Check that the iPod shows its menu") {
		t.Fatalf("%v, looked %d times\n%s", err, r.looks, out.String())
	}
}
