// SPDX-License-Identifier: GPL-3.0-only

// Package flow is the OS-agnostic guided install state machine. It owns
// the seven-step flow, drives the device
// and bundle layers, and reports to a front end through UI (TextUI for the
// CLI; the GUIs implement their own).
//
// The ONB step is just sending the embedded universal freeboot install.dfu
// (approach B, device-verified) — no host-side ONB patching. The OSOS step
// applies a recipe to the user's own firmware.
package flow

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// Small wrappers so the Restore + stepExtract bodies read as one
// story without the mix of os. / filepath. / time. prefixes breaking
// a line.
var (
	osGetenv       = os.Getenv
	osUserCacheDir = platform.UserCacheDir
	osTempDir      = os.TempDir
	osMkdirAll     = os.MkdirAll
	filepathJoin   = filepath.Join
	timeNow        = time.Now
	timeSince      = time.Since
)

// Step is one stage of the guided flow.
type Step struct {
	Name string
	Do   func(st *state) error
}

// dfuReentryWait is how long the flow waits for the user to take the iPod
// out of haxed DFU and back into standard DFU.
const dfuReentryWait = 5 * time.Minute

// Options tunes the flow.
//
// Firmware "1.3" (device.VideoFirmware) installs on a 5.5G instead
// (installVideo): only when asked for explicitly, which no front end does.
type Options struct {
	RecipeDir string // development override: a bluewheel --emit-recipe dir
	Firmware  string // optional explicit firmware; empty = device.IdentifyOF
	Profile   string // embedded recipe profile; empty = bundle.DefaultProfile

	// The 5.5G (Firmware "1.3") only:
	Disk   string // the iPod's whole-disk node; empty = the only one attached
	IPSW   string // Apple's iPod_25.1.3.ipsw; empty = download into the cache
	DryRun bool   // build and plan, write nothing
}

// errVideoOnly refuses the 5.5G's options on a Classic command.
func errVideoOnly(cmd string) error {
	return fmt.Errorf("%s: --disk, --ipsw and --dry-run are for --fw %s (the 5.5G)", cmd,
		device.VideoFirmware)
}

// FlashOSOSOptions drives FlashOSOS (steps 4-6 only).
type FlashOSOSOptions struct {
	RecipeDir string // development override: a bluewheel --emit-recipe dir
	Firmware  string // empty = default supported firmware
	Profile   string // embedded recipe profile; empty = bundle.DefaultProfile
}

// recipeSource is where the OSOS recipe comes from: a --recipe dir
// (development) or the one embedded in this binary for fw/profile.
type recipeSource struct{ dir, fw, profile string }

func newRecipeSource(dir, fw, profile string) recipeSource {
	if profile == "" {
		profile = bundle.DefaultProfile
	}
	return recipeSource{dir: dir, fw: fw, profile: profile}
}

func (r recipeSource) String() string {
	if r.dir != "" {
		return r.dir
	}
	return "embedded " + r.fw + "/" + r.profile
}

// check loads the recipe without applying it, so a missing or unpinned
// one fails before anything touches the iPod.
func (r recipeSource) check() error {
	if r.dir == "" {
		_, err := bundle.LoadEmbedded(r.fw, r.profile)
		return err
	}
	lr, err := bundle.LoadRecipeDir(r.dir)
	if err == nil && r.fw != "" && lr.Firmware != r.fw {
		err = fmt.Errorf("recipe %s is for firmware %s, not %s", r.dir, lr.Firmware, r.fw)
	}
	return err
}

// checkProfile is the pre-flight check while the firmware is still
// unknown (it is read off the iPod later): some embedded recipe for the
// profile must exist.
func (r recipeSource) checkProfile() error {
	if r.dir != "" {
		_, err := bundle.LoadRecipeDir(r.dir)
		return err
	}
	var firmwares []string
	for _, id := range bundle.EmbeddedRecipes() {
		if !slices.Contains(firmwares, id.Firmware) {
			firmwares = append(firmwares, id.Firmware)
		}
	}
	for _, fw := range firmwares {
		if bundle.Embedded(fw, r.profile) {
			return nil
		}
	}
	fw := r.fw
	if fw == "" && len(firmwares) > 0 {
		fw = firmwares[0]
	}
	_, err := bundle.LoadEmbedded(fw, r.profile) // the descriptive error
	return err
}

// load returns the recipe with the checks check() applies.
func (r recipeSource) load() (*bundle.LoadedRecipe, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if r.dir != "" {
		return bundle.LoadRecipeDir(r.dir)
	}
	return bundle.LoadEmbedded(r.fw, r.profile)
}

// donors lists the pieces of another firmware the recipe copies (lba48 on
// 1.1.2), as the device layer decrypts and caches them.
func (r recipeSource) donors() ([]device.DonorRange, error) {
	lr, err := r.load()
	if err != nil {
		return nil, err
	}
	fw, slices, op := lr.Donor()
	var ranges []device.DonorRange
	for _, s := range slices {
		ranges = append(ranges, device.DonorRange{Firmware: fw, Offset: op.FileOffset(s),
			Size: int(s.Size), SHA256: s.SHA256})
	}
	return ranges, nil
}

// build applies the recipe to the stock inputs and the donor pieces (in
// donors() order); every hash gate runs in bundle.BuildBundleDonor.
func (r recipeSource) build(osos, mse []byte, donor [][]byte) ([]byte, error) {
	lr, err := r.load()
	if err != nil {
		return nil, err
	}
	_, slices, _ := lr.Donor()
	var pieces bundle.DonorBytes
	if len(slices) > 0 {
		if len(donor) != len(slices) {
			return nil, fmt.Errorf("recipe needs %d donor pieces, have %d", len(slices), len(donor))
		}
		pieces = bundle.DonorBytes{}
		for i, sl := range slices {
			pieces[sl.Source] = donor[i]
		}
	}
	return bundle.BuildBundleDonor(lr, osos, mse, pieces)
}

// requestedFirmware is the firmware the user asked for: --fw, else
// $WHEELHOUSE_FW, else "" (autodetect from the iPod).
func requestedFirmware(explicit string) string {
	if explicit == "" {
		explicit = osGetenv("WHEELHOUSE_FW")
	}
	return explicit
}

// identify reads the iPod's model over an open disk-mode handle and picks
// the firmware: the detected one, or the requested one if it matches the
// hardware (device.ResolveDetected refuses a mismatch).
func identify(ui UI, d *device.Device, requested string) (string, error) {
	_, fw, err := identifyInfo(ui, d, requested)
	return fw, err
}

// identifyInfo is identify, also returning what the iPod reported.
func identifyInfo(ui UI, d *device.Device, requested string) (device.DeviceInfo, string, error) {
	info, err := d.Identify()
	if err != nil {
		return info, "", err
	}
	ui.Detected(info)
	fw, err := device.ResolveDetected(requested, info)
	return info, fw, err
}

// newDevice is an unopened Device for the iPod b (nil: a new binding),
// whose status lines go to the UI.
func newDevice(ui UI, b *device.Binding) *device.Device {
	return &device.Device{Log: ui.Info, Bound: b}
}

// newClassic is a binding for a run on an iPod classic, bound to nothing
// yet.
func newClassic() *device.Binding { return &device.Binding{Kind: device.KindClassic} }

// RestoreOptions picks the firmware and (optionally) a local IPSW for
// the restore-to-stock path. Pins are the ones embedded from the bluewheel
// submodule unless PinsFile (or $WHEELHOUSE_FIRMWARE_JSON) overrides them.
//
// Firmware "1.3" (device.VideoFirmware) restores a 5.5G instead
// (restoreVideo): only when asked for explicitly, which no front end does.
type RestoreOptions struct {
	Firmware string // e.g. "2.0.4"; empty = detected
	IPSW     string // local path; empty = download into the cache
	PinsFile string // development override: a bluewheel firmware.json

	// The 5.5G (Firmware "1.3") only:
	Disk         string // the iPod's whole-disk node; empty = the only one attached
	DryRun       bool   // plan and report, write nothing
}

// state is the data carried between steps for one install.
type state struct {
	ui         UI
	opts       Options
	recipe     recipeSource
	dev        *device.Device
	bound      *device.Binding // the iPod this run works on (device.Binding)
	requested  string // --fw / $WHEELHOUSE_FW; "" = autodetect
	identified bool   // st.of was read off the iPod (step 1)
	info       device.DeviceInfo // the iPod, once read in disk mode
	of         string // firmware identity, e.g. "2.0.4"
	osos  []byte   // decrypted stock OSOS
	mse   []byte   // stock firmware bundle
	donor [][]byte // donor pieces the recipe copies (lba48), in recipeSource.donors() order

	bundle []byte // pre-built patched bundle; nil = build in stepFlashOSOS
	inDFU  bool   // the iPod waits in DFU (Update's decrypt): a stop says how to restart it
	flashed bool  // the custom firmware is flashed: a stop says so
}

// Steps is the canonical seven-step flow.
var Steps = []Step{
	{"Identify the iPod, enter DFU mode", stepWaitDFU},
	{"Get and decrypt Apple's firmware", stepExtract},
	{"Install the bootloader patch", stepInstallONB},
	{"Restart into Apple's firmware", stepWaitOSOS},
	{"Flash the custom firmware", stepFlashOSOS},
	{"Restart", stepFinalReboot},
	{"Check that it started", stepDone},
}

// Run executes the guided flow, reporting each step to ui.
func Run(ui UI, opts Options) error {
	if opts.Firmware == device.VideoFirmware {
		return installVideo(ui, opts)
	}
	if opts.Disk != "" || opts.IPSW != "" || opts.DryRun {
		return errVideoOnly("install")
	}
	requested := requestedFirmware(opts.Firmware)
	fw, err := device.ResolveFirmware(requested) // the default when autodetecting
	if err != nil {
		return err
	}
	src := newRecipeSource(opts.RecipeDir, fw, opts.Profile)
	if requested != "" {
		err = src.check()
	} else {
		err = src.checkProfile()
	}
	if err != nil {
		return err
	}
	st := &state{ui: ui, opts: opts, recipe: src, requested: requested, bound: newClassic()}
	startFlow(ui)
	defer endFlow(ui)
	defer func() { st.dev.Close() }()
	for i, s := range Steps {
		err := checkAbort()
		if err == nil {
			ui.Step(i+1, len(Steps), s.Name)
			err = s.Do(st)
		}
		if errors.Is(err, ErrAborted) {
			// Steps 1-2 write nothing; step 3 is the bootloader patch.
			switch {
			case st.flashed:
				return stopped(stoppedFlashed)
			case i < 3:
				return stopped(stoppedInDFU)
			}
			return stopped(stoppedPatched)
		}
		if err != nil {
			return fmt.Errorf("%d. %s: %w", i+1, s.Name, err)
		}
	}
	return nil
}

// UpdateOptions drives Update.
type UpdateOptions struct {
	RecipeDir string // development override: a bluewheel --emit-recipe dir
	Firmware  string // empty = detected
	Profile   string // features (bundle.Manifest.Resolve); empty = bundle.DefaultProfile
	// Freebooted: the user says the iPod has the patched bootloader,
	// though wheelhouse didn't install it here (KnownBootloader).
	Freebooted bool
	// CacheOnly: fail instead of entering DFU when the decrypted firmware
	// is not cached (flash-osos).
	CacheOnly bool

	// The 5.5G (Firmware "1.3") only, as in Options. There, update is
	// install: the 5.5G has no bootloader patch to keep or skip.
	Disk   string
	IPSW   string
	DryRun bool
}

// UpdateSteps are Update's steps, for front ends that list them up front.
var UpdateSteps = []Step{
	{"Identify the iPod", nil},
	{"Get Apple's firmware", nil},
	{"Flash the custom firmware", stepFlashOSOS},
	{"Restart", stepFinalReboot},
	{"Check that it started", stepVerify},
}

// Update flashes custom firmware on an iPod that already has the patched
// bootloader (a full install before, here or elsewhere): no bootloader
// patch, and no DFU at all when the decrypted firmware is in the cache.
// Otherwise DFU is entered only to decrypt it, and the iPod restarted
// normally afterwards. The bundle is built and hash-gated before anything
// is written.
func Update(ui UI, opts UpdateOptions) error {
	if opts.Firmware == device.VideoFirmware {
		// No bootloader patch on the 5.5G: an update is an install.
		if opts.Freebooted || opts.CacheOnly {
			return fmt.Errorf("update --fw %s: --freebooted and flash-osos are for the iPod "+
				"classic's bootloader patch; the 5.5G has none (use install or update)", device.VideoFirmware)
		}
		return installVideo(ui, Options{RecipeDir: opts.RecipeDir, Firmware: opts.Firmware,
			Profile: opts.Profile, Disk: opts.Disk, IPSW: opts.IPSW, DryRun: opts.DryRun})
	}
	if opts.Disk != "" || opts.IPSW != "" || opts.DryRun {
		return errVideoOnly("update")
	}
	// Fail before USB on anything that doesn't need the iPod.
	preFW, err := device.ResolveFirmware(opts.Firmware)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	pre := newRecipeSource(opts.RecipeDir, preFW, opts.Profile)
	if opts.Firmware != "" {
		err = pre.check()
	} else {
		err = pre.checkProfile()
	}
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	bound := newClassic()
	st := &state{ui: ui, opts: Options{RecipeDir: opts.RecipeDir, Firmware: opts.Firmware,
		Profile: opts.Profile}, dev: newDevice(ui, bound), bound: bound, requested: opts.Firmware}
	startFlow(ui)
	defer endFlow(ui)
	defer func() { st.dev.Close() }()
	if err := updateSteps(st, opts); err != nil {
		if errors.Is(err, ErrAborted) {
			switch {
			case st.flashed:
				return stopped(stoppedFlashed)
			case st.inDFU:
				return stopped(stoppedInDFU)
			}
			return stopped(stoppedNothing)
		}
		return err
	}
	return nil
}

// updateSteps is Update after its checks.
func updateSteps(st *state, opts UpdateOptions) error {
	ui := st.ui
	total := len(UpdateSteps)

	ui.Step(1, total, UpdateSteps[0].Name)
	if err := onlyOneIPod(true); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	ui.Instruct("Connect the iPod with its firmware running.")
	if err := st.dev.WaitDiskMode(); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	info, fw, err := identifyInfo(ui, st.dev, opts.Firmware)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	if err := checkFreebooted(ui, info, opts.Freebooted, fw); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	src := newRecipeSource(opts.RecipeDir, fw, opts.Profile)
	if err := src.check(); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	st.recipe, st.of, st.info, st.identified = src, fw, info, true

	ui.Step(2, total, UpdateSteps[1].Name+" "+fw)
	ranges, err := src.donors()
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	in, err := device.LoadCachedFirmware(fw, ranges)
	switch {
	case err == nil:
		ui.Info("firmware loaded from the cache (no DFU needed)")
	case (errors.Is(err, device.ErrOsosNotCached) || errors.Is(err, device.ErrDonorNotCached)) && !opts.CacheOnly:
		if in, err = decryptForUpdate(st, fw, ranges); err != nil {
			return fmt.Errorf("update: %w", err)
		}
	default:
		return fmt.Errorf("update: %w", err)
	}
	st.osos, st.mse, st.donor = in.Osos, in.MSE, in.Donor
	ui.Info("assembling the firmware bundle from the recipe (" + src.String() + ")")
	if st.bundle, err = src.build(st.osos, st.mse, st.donor); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	ui.Info("bundle verified against the recipe's tested hash")

	for i, s := range UpdateSteps[2:4] {
		if err := checkAbort(); err != nil {
			return err
		}
		ui.Step(3+i, total, s.Name)
		if err := s.Do(st); err != nil {
			return fmt.Errorf("update: %s: %w", s.Name, err)
		}
	}
	ui.Step(total, total, UpdateSteps[total-1].Name)
	if err := stepVerify(st); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	recordPatched(ui, st.info, "install", st.of, st.recipe.profile)
	ui.Info("Custom firmware updated; the iPod restarts into it.")
	return nil
}

// decryptForUpdate gets the decrypted firmware the cache lacks: DFU (the
// boot ROM's, which doesn't involve the bootloader), the on-device
// decrypt, then a normal restart back into the iPod's firmware.
func decryptForUpdate(st *state, fw string, ranges []device.DonorRange) (*device.FirmwareInputs, error) {
	ui := st.ui
	st.dev.Close()
	ui.Info("Apple's firmware isn't decrypted on this computer yet: that needs DFU mode " +
		"once (nothing is written to the iPod there).")
	ui.Instruct("Put the iPod into DFU: hold Menu+Select about 8 seconds, until the screen goes blank.")
	dev, err := device.WaitDFU(2*time.Minute, st.bound)
	if err != nil {
		return nil, err
	}
	dev.Log = ui.Info
	st.dev = dev
	st.inDFU = true
	warned := false
	in, err := dev.DownloadFirmware(fw, ranges, func(fraction float64) {
		if fraction < 1 && !warned {
			ui.Info("decrypting the firmware on the iPod: 15-20 min the first time, cached afterwards")
			warned = true
		}
		if warned {
			ui.Progress("Decrypting", fraction)
		}
	})
	if err != nil {
		return nil, err
	}
	// Restart the iPod into its firmware ourselves (the watchdog, through
	// the same exploit), rather than asking for Menu+Select; ask only if
	// that fails or the iPod doesn't come back.
	manual := func() {
		ui.Instruct("Decryption done. Restart the iPod normally: hold Menu+Select until the Apple " +
			"logo appears, then let go, and keep it connected.")
	}
	restartErr := dev.RestartFromDFU()
	dev.Close()
	st.inDFU = false
	if restartErr != nil {
		ui.Info("decryption done; wheelhouse couldn't restart the iPod itself: " + restartErr.Error())
		manual()
	} else {
		ui.Info("decryption done; the iPod restarts into its firmware")
	}
	st.dev = newDevice(ui, st.bound)
	var waitErr error
	for try := 0; try < 3; try++ { // a few minutes for the restart
		if try == 1 && restartErr == nil {
			manual() // it didn't come back by itself within a minute
		}
		waitErr = st.dev.WaitDiskMode()
		if waitErr == nil || errors.Is(waitErr, device.ErrSeveralIPods) ||
			errors.Is(waitErr, device.ErrOtherIPod) || errors.Is(waitErr, device.ErrAborted) {
			break
		}
	}
	if waitErr != nil {
		return nil, waitErr
	}
	again, fw2, err := identifyInfo(ui, st.dev, fw)
	if err != nil {
		return nil, err
	}
	if ipodKey(again) != ipodKey(st.info) || fw2 != fw {
		return nil, errors.New("a different iPod came back after the restart; nothing was flashed")
	}
	return in, nil
}

// FlashOSOS is Update for development (`wheelhouse flash-osos`): the
// decrypted firmware must be in the cache (no DFU), and the user vouches
// for the bootloader patch.
func FlashOSOS(ui UI, opts FlashOSOSOptions) error {
	return Update(ui, UpdateOptions{RecipeDir: opts.RecipeDir, Firmware: opts.Firmware,
		Profile: opts.Profile, Freebooted: true, CacheOnly: true})
}

// Restore flashes the user's own stock firmware back onto the iPod,
// from disk mode (05ac:1261). It is the first line of defence against
// a bad install: the device is expected to already be in disk mode
// (either because the install flow got there, or because the iPod
// booted stock OSOS normally), and Restore does nothing but
// re-flash the Apple-provided MSE through the 0xC6 USBMS updater.
//
// Pins (embedded, or opts.PinsFile / $WHEELHOUSE_FIRMWARE_JSON) gate
// every byte before the flash starts. If the hashes don't match (wrong firmware, corrupt IPSW, …)
// Restore refuses to flash and returns.
//
// Flow:
//  1. open libusb, WaitDiskMode (poll 05ac:1261), identify the model
//     (SCSI INQUIRY) and pick its firmware; refuse a --fw it can't run.
//  2. extract stock MSE from the IPSW (download if --ipsw omitted).
//  3. verify stock MSE sha256 against firmware.json.
//  4. FlashBundle over the 0xC6 updater.
//  5. Reboot (finalize + eject).
func Restore(ui UI, opts RestoreOptions) error {
	startFlow(ui)
	defer endFlow(ui)
	err := restore(ui, opts)
	if errors.Is(err, ErrAborted) {
		return stopped(stoppedNothing)
	}
	return err
}

func restore(ui UI, opts RestoreOptions) error {
	if opts.Firmware == device.VideoFirmware {
		return restoreVideo(ui, opts)
	}
	if opts.Disk != "" || opts.DryRun {
		return fmt.Errorf("restore: --disk and --dry-run are for --fw %s (the 5.5G)",
			device.VideoFirmware)
	}
	// One iPod at a time; an iPod with video never shows up as a Classic in
	// disk mode: say what it is instead of waiting for one.
	if err := onlyOneIPod(true); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	var override *device.FirmwarePins
	if opts.PinsFile != "" { // fail before USB on an unreadable override
		var err error
		if override, err = device.LoadFirmwarePins(opts.PinsFile); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
	}
	if opts.Firmware != "" { // fail before USB on a bad explicit choice
		if _, err := device.ResolveFirmware(opts.Firmware); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
	}

	// Identify first (INQUIRY only): the model decides which stock
	// firmware is restored.
	ui.Step(1, 4, "Wait for the iPod in disk mode")
	ui.Instruct("Connect the iPod with its firmware running (or reset it and hold Select+Play for disk mode).")
	d := newDevice(ui, newClassic())
	if err := d.WaitDiskMode(); err != nil {
		return err
	}
	defer d.Close()
	info, fw, err := identifyInfo(ui, d, opts.Firmware)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	pf, err := device.PinsFor(fw)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if override != nil {
		override.Firmware, override.IPSWName = pf.Firmware, pf.IPSWName
		pf = override
	}

	// Resolve the IPSW path: either as given, or download it into the
	// user's cache (same convention device.Device.DownloadFirmware uses).
	ipsw := opts.IPSW
	if ipsw == "" {
		cache := osGetenv("WHEELHOUSE_IPSW_CACHE")
		if cache == "" {
			cacheRoot, _ := osUserCacheDir()
			if cacheRoot == "" {
				cacheRoot = osTempDir()
			}
			cache = filepathJoin(cacheRoot, "wheelhouse", "ipsw")
		}
		if err := osMkdirAll(cache, 0o755); err != nil {
			return fmt.Errorf("restore: mkdir %s: %w", cache, err)
		}
		ipsw = filepathJoin(cache, pf.IPSWName)
		ui.Step(2, 4, "Get Apple's firmware "+fw)
		ui.Info("cache: " + ipsw)
		if err := device.DownloadIPSW(fw, ipsw); err != nil {
			return err
		}
	} else {
		ui.Step(2, 4, "Read Apple's firmware "+fw)
	}
	ui.Info("extracting and checking " + pf.MSEName)
	mse, err := device.ExtractMSEFromIPSW(ipsw, pf.MSEName)
	if err != nil {
		return err
	}
	if err := device.VerifyBytes("stock MSE", mse, pf.MSEBytes, pf.MSESHA256); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	ui.Info("sha256 " + pf.MSESHA256 + " matches the pin")

	ui.Step(3, 4, "Flash the stock firmware")
	if err := recheck(d.Bound, device.KindClassic, device.ModeDisk); err != nil {
		return fmt.Errorf("restore: %w; nothing was written", err)
	}
	if err := beginWrite(ui); err != nil {
		return err
	}
	defer endWrite(ui) // the flash and the restart that finishes it
	err = d.FlashBundle(mse, func(p int) { ui.Progress("Flashing", float64(p)/100) })
	if err != nil {
		return err
	}
	// Apple's bundle carries its bootloader updater, which puts the stock
	// bootloader back on the next start: an install is needed again.
	recordStock(ui, info)
	ui.Step(4, 4, "Restart")
	if err := d.Reboot(); err != nil {
		return err
	}
	ui.Info("done: the iPod restarts on the stock firmware (and Apple's bootloader).")
	return nil
}

// Doctor reports host readiness: can we open libusb, is an iPod
// present in DFU, do the two recovery-entry payload sizes match the
// pins. Everything here is non-destructive; it does not haxdfu or
// write anything.
func Doctor(out io.Writer) error {
	fmt.Fprintln(out, "wheelhouse doctor")
	// Payload sizes — a pure-Go check, always on.
	fmt.Fprintf(out, "  [ok] HaxdfuN3GPayload: %d bytes\n", len(device.HaxdfuN3GPayload))
	fmt.Fprintf(out, "  [ok] DecryptN3GPayload: %d bytes\n", len(device.DecryptN3GPayload))
	fmt.Fprintf(out, "  [ok] install.dfu (freeboot ONB installer): %d bytes\n", len(device.InstallDFUBytes()))

	// USB context.
	ctx, err := device.NewUSBContext()
	if err != nil {
		fmt.Fprintf(out, "  [X ] libusb: %v\n", err)
		return nil
	}
	defer ctx.Close()
	fmt.Fprintln(out, "  [ok] libusb initialized")
	if a := platform.CheckUSBAccess(); a.OK {
		fmt.Fprintln(out, "  [ok] USB access for this user")
	} else {
		fmt.Fprintf(out, "  [X ] USB access: %s (run `wheelhouse setup-usb`)\n", a.Reason)
	}

	// One iPod at a time.
	if list, ok := listIPods(); ok {
		switch {
		case len(list) == 0:
			fmt.Fprintln(out, "  [--] no iPod connected")
		case len(list) == 1:
			fmt.Fprintf(out, "  [ok] iPod connected: %s\n", list[0])
		default:
			fmt.Fprintf(out, "  [X ] %v\n", device.SeveralIPods(list))
		}
	}

	// Device present?
	dev, err := ctx.OpenVIDPID(device.USBVendorID, device.USBProductDFU)
	if err != nil {
		fmt.Fprintf(out, "  [--] iPod in DFU (%04x:%04x): not present (hold Menu+Select to enter)\n",
			device.USBVendorID, device.USBProductDFU)
	} else {
		fmt.Fprintf(out, "  [ok] iPod in DFU (%04x:%04x) found\n",
			device.USBVendorID, device.USBProductDFU)
		dev.Close()
	}

	if ids := bundle.EmbeddedRecipes(); len(ids) > 0 {
		for _, id := range ids {
			if _, err := bundle.LoadEmbedded(id.Firmware, id.Profile); err != nil {
				fmt.Fprintf(out, "  [X ] embedded recipe %s: %v\n", id, err)
			} else {
				fmt.Fprintf(out, "  [ok] embedded recipe %s\n", id)
			}
		}
	} else {
		fmt.Fprintln(out, "  [--] embedded OSOS recipes: none in this build "+
			"(make recipes-fetch / recipes-local, or `install --recipe <dir>`)")
	}
	fmt.Fprintln(out, "Help: https://github.com/d3vil-st/ipod-classic-wheelhouse")
	return nil
}

// useFirmware fixes the install's firmware and re-checks the recipe for it.
func (st *state) useFirmware(fw string) error {
	st.of = fw
	st.recipe.fw = fw
	return st.recipe.check()
}

func stepWaitDFU(st *state) error {
	ui := st.ui
	if err := onlyOneIPod(true); err != nil {
		return err
	}
	diskMode, dfu := device.Present()
	wait := 30 * time.Second
	if diskMode && !dfu {
		// Plugged in normally: read the model before DFU hides it.
		ui.Info("iPod connected in disk mode; reading its model...")
		d := newDevice(ui, st.bound)
		err := d.WaitDiskMode()
		var fw string
		if err == nil {
			fw, err = identify(ui, d, st.requested)
		}
		d.Close()
		if err != nil {
			return err
		}
		if err := st.useFirmware(fw); err != nil {
			return err
		}
		st.identified = true
		wait = 2 * time.Minute
	} else {
		fw, err := device.ResolveFirmware(st.requested)
		if err != nil {
			return err
		}
		if err := st.useFirmware(fw); err != nil {
			return err
		}
		ui.Info(fmt.Sprintf("The model can't be read in DFU; assuming firmware %s. Step 4 checks\n"+
			"the model before anything firmware-specific is flashed. (Connect the iPod\n"+
			"normally first to have it detected up front.)", fw))
	}
	ui.Instruct("Put the iPod into DFU: hold Menu+Select about 8 seconds, until the screen goes blank.")
	dev, err := device.WaitDFU(wait, st.bound)
	if err != nil {
		// An iPod with video has no DFU mode (Menu+Select only resets it):
		// say what is connected.
		if verr := onlyOneIPod(true); verr != nil {
			return verr
		}
		return err
	}
	dev.Log = ui.Info
	st.dev = dev
	ui.Info("iPod in DFU")
	return nil
}

func stepExtract(st *state) error {
	ui := st.ui
	// NOTE: no up-front Haxdfu here — install.dfu (step 3) must run
	// in standard DFU. DownloadFirmware only Haxdfus on cache miss
	// (where we really do need to decrypt via the recovery-entry
	// payload); the user is then asked to re-enter DFU before step 3
	// so the ONB installer runs against the stock DFU loader.
	of := st.of // fixed in step 1 (detected, requested or the default)
	ui.Info("firmware: " + of)
	ranges, err := st.recipe.donors()
	if err != nil {
		return err
	}
	if len(ranges) > 0 {
		ui.Info(fmt.Sprintf("the recipe also uses %d pieces of the %s firmware (lba48), decrypted "+
			"on the iPod and checked against their pins", len(ranges), ranges[0].Firmware))
	}
	warned := false
	in, err := st.dev.DownloadFirmware(of, ranges, func(fraction float64) {
		if fraction < 1.0 && !warned {
			// A real on-device decrypt is running (the cache-hit path
			// never sees this).
			ui.Info("decrypting the firmware on the iPod: 15-20 min the first time, " +
				"cached afterwards (and resumable if interrupted)")
			warned = true
		}
		if warned {
			ui.Progress("Decrypting", fraction)
		}
	})
	if err != nil {
		return err
	}
	st.mse, st.osos, st.donor = in.MSE, in.Osos, in.Donor
	if in.Haxed {
		// The decrypt left the iPod in haxed DFU, where install.dfu won't
		// run: have the user bring it back into standard DFU and go on.
		st.dev.Close()
		ui.Instruct("Decryption done. Now unplug the iPod, hold Menu+Select about 8 seconds " +
			"until the screen goes blank, and plug it back into the same USB port.")
		dev, err := device.WaitDFUReentry(dfuReentryWait, st.bound)
		if err != nil {
			return err
		}
		dev.Log = ui.Info
		st.dev = dev
		ui.Info("iPod back in DFU")
	} else {
		ui.Info("firmware loaded from the cache (no on-device decrypt needed)")
	}

	// Build + hash-gate the patched bundle now, before step 3 writes
	// anything to the device: a bad recipe or input fails here instead
	// of after the ONB is already patched.
	ui.Info("assembling the firmware bundle from the recipe (" + st.recipe.String() + ")")
	st.bundle, err = st.recipe.build(st.osos, st.mse, st.donor)
	if err != nil {
		return err
	}
	ui.Info("bundle verified against the recipe's tested hash")
	return nil
}

func stepInstallONB(st *state) error {
	// The embedded universal freeboot install.dfu patches the ONB itself,
	// identifying the firmware on-device; wheelhouse only sends it.
	if err := recheck(st.bound, device.KindClassic, device.ModeDFU); err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	st.ui.Info("sending the bootloader installer (it patches the iPod's boot flash itself)...")
	if err := beginWrite(st.ui); err != nil {
		return err
	}
	defer endWrite(st.ui)
	return st.dev.SendInstallDFU()
}

func stepWaitOSOS(st *state) error {
	st.ui.Instruct("The iPod restarts into its own firmware; reconnect the cable if it asks.")
	if err := st.dev.WaitDiskMode(); err != nil {
		if errors.Is(err, device.ErrSeveralIPods) || errors.Is(err, device.ErrOtherIPod) {
			err = fmt.Errorf("%w; nothing was flashed to the OSOS (the patched bootloader starts "+
				"Apple's firmware as before); re-run install with only this iPod connected", err)
		}
		return err
	}
	// Step 5 is the first firmware-specific write: confirm the model now.
	requested := st.requested
	if st.identified {
		requested = st.of
	}
	info, fw, err := identifyInfo(st.ui, st.dev, requested)
	if err == nil && fw != st.of {
		err = fmt.Errorf("this iPod runs %s, but the inputs were prepared for %s", fw, st.of)
	}
	if err != nil {
		return fmt.Errorf("%w; nothing was flashed to the OSOS (the patched ONB still "+
			"boots the stock OSOS); re-run install", err)
	}
	// The patched bootloader has started the iPod: later updates can skip
	// DFU and the patch.
	st.info = info
	recordPatched(st.ui, info, "install", fw, "")
	return nil
}

// Identify waits for an iPod in disk mode and reports its model, the
// firmware it runs and whether this build can install on it. It sends
// only INQUIRY commands. With more than one iPod connected it reports each
// (identifySeveral), and never takes over a USB connection.
func Identify(out io.Writer, raw bool) error {
	list, known := listIPods()
	if known && len(list) > 1 {
		return identifySeveral(out, raw, list)
	}
	info, plist, err := ReadIPodInfo()
	if err == nil && info.Platform() == device.PlatformPP502x {
		if raw {
			fmt.Fprintf(out, "%s\n", plist)
		}
		return identifyVideo(out, &info, "")
	}
	if err != nil && known && len(list) == 1 && list[0].Kind == device.KindVideo {
		// An iPod with video is never in a Classic's disk mode: read what
		// its disk shows instead of waiting for one.
		return identifyVideo(out, nil, "")
	}
	if err != nil {
		// Not readable through the system's SCSI layer: take over the USB
		// connection instead (the iPod's disk drops from the desktop
		// meanwhile).
		fmt.Fprintf(out, "==> Wait for iPod in disk mode (%v)\n", err)
		d := &device.Device{Log: func(s string) { fmt.Fprintln(out, "    "+s) }}
		if err := d.WaitDiskMode(); err != nil {
			return err
		}
		defer d.Close()
		if info, err = d.Identify(); err != nil {
			return err
		}
	}
	if raw && plist != nil {
		fmt.Fprintf(out, "%s\n", plist)
	}
	printClassic(out, info)
	return nil
}

// identifySeveral is identify with more than one iPod connected: each one
// as far as the system's SCSI layer shows it (by the FireWire GUID its
// SysInfoExtended reports, which is its USB serial), and the refusal every
// write gives meanwhile.
func identifySeveral(out io.Writer, raw bool, list []device.AttachedIPod) error {
	fmt.Fprintf(out, "%s.\n", upperFirst(device.SeveralIPods(list).Error()))
	fmt.Fprintln(out, "install, update and restore refuse until only one is connected.")
	type read struct {
		info  device.DeviceInfo
		plist []byte
	}
	var infos []read
	var readErr error
	for _, node := range findIPodSGs() {
		info, plist, err := readSysInfoSG(node)
		if err != nil {
			readErr = err
			continue
		}
		infos = append(infos, read{info, plist})
	}
	for _, p := range list {
		where := "disk mode"
		if p.Mode == device.ModeDFU {
			where = "DFU mode"
		}
		if p.Port != "" {
			where += ", USB port " + p.Port
		}
		fmt.Fprintf(out, "==> %s (%s)\n", p, where)
		if p.Mode == device.ModeDFU {
			fmt.Fprintln(out, "    model:      can't be read in DFU mode")
			continue
		}
		i := slices.IndexFunc(infos, func(r read) bool {
			return p.Serial != "" && device.SameSerial(r.info.FireWireGUID, p.Serial)
		})
		if i < 0 {
			why := "its disk isn't attached to the system"
			if readErr != nil {
				why = readErr.Error()
				if errors.Is(readErr, os.ErrPermission) {
					why += "; try sudo"
				}
			}
			fmt.Fprintf(out, "    details:    can't be read (%s)\n", why)
			continue
		}
		if raw {
			fmt.Fprintf(out, "%s\n", infos[i].plist)
		}
		if infos[i].info.Platform() == device.PlatformPP502x {
			if err := identifyVideo(out, &infos[i].info, p.Serial); err != nil {
				fmt.Fprintf(out, "    disk:       %v\n", err)
			}
			continue
		}
		printClassic(out, infos[i].info)
	}
	return nil
}

// The SCSI-layer reads identifySeveral makes, replaceable in tests.
var (
	findIPodSGs   = device.FindIPodSGs
	readSysInfoSG = device.ReadSysInfoSG
)

// printClassic prints what an iPod classic reported.
func printClassic(out io.Writer, info device.DeviceInfo) {
	fmt.Fprintf(out, "    model:      %s\n", orUnknown(info.Model))
	fmt.Fprintf(out, "    family:     UpdaterFamilyID %d, FamilyID %d\n", info.UpdaterFamilyID, info.FamilyID)
	fmt.Fprintf(out, "    firmware:   %s running (internal build %s); this hardware runs %s\n",
		orUnknown(info.VisibleBuildID), orUnknown(info.BuildID), orUnknown(info.Firmware))
	fmt.Fprintf(out, "    serial:     %s\n", orUnknown(info.SerialNumber))
	fmt.Fprintf(out, "    FireWire:   %s\n", orUnknown(info.FireWireGUID))
	if info.DiskBytes > 0 {
		fmt.Fprintf(out, "    capacity:   %.0f GB\n", float64(info.DiskBytes)/1e9)
	}
	fmt.Fprintf(out, "    disk:       %s\n", orUnknown(info.DiskFormat()))
	fmt.Fprintf(out, "    language:   %s\n", orUnknown(info.Language))
	if bs := CheckBuild(info, info.Firmware); bs.Profile != "" {
		fmt.Fprintf(out, "    custom fw:  %s (%s); the bootloader is patched\n",
			bs.Profile, describeBluewheel(info))
		switch bs.Update {
		case "current":
			fmt.Fprintln(out, "    update:     none: this is the build wheelhouse installs")
		case "available":
			fmt.Fprintf(out, "    update:     available (bluewheel %s): `wheelhouse update`\n", bs.Available)
		case "ipod-newer":
			fmt.Fprintf(out, "    update:     the iPod's build is newer than this wheelhouse's (%s)\n", bs.Available)
		case "different":
			fmt.Fprintf(out, "    update:     this wheelhouse has another build (bluewheel %s): `wheelhouse update`\n",
				orUnknown(bs.Available))
		}
	} else if b, ok := KnownBootloader(info); ok {
		fmt.Fprintf(out, "    bootloader: patched by wheelhouse on %s\n", b.Since.Local().Format("2 Jan 2006"))
	}
	if info.CorruptData {
		fmt.Fprintln(out, "    WARNING:    the iPod reports its data partition as corrupt; restore it first")
	}
	fw, err := device.ResolveDetected("", info)
	if err != nil {
		fmt.Fprintf(out, "    install:    not supported (%v)\n", err)
		return
	}
	if len(bundle.EmbeddedProfiles(fw)) == 0 {
		fmt.Fprintf(out, "    install:    firmware %s is supported, but this build embeds no recipe for it\n", fw)
		return
	}
	fmt.Fprintln(out, "    install:    supported; choose features with `install --profile <features>`:")
	printFeatures(out, fw, "      ")
}

// Profiles prints what this build can install on fw ("" = every
// firmware it has recipes for): the features, how to combine them, and
// the presets.
func Profiles(out io.Writer, fw string) error {
	if fw != "" && fw != device.VideoFirmware {
		if _, err := device.ResolveFirmware(fw); err != nil {
			return err
		}
	}
	var firmwares []string
	for _, id := range bundle.EmbeddedRecipes() {
		if (fw == "" || id.Firmware == fw) && !slices.Contains(firmwares, id.Firmware) {
			firmwares = append(firmwares, id.Firmware)
		}
	}
	if len(firmwares) == 0 {
		return fmt.Errorf("this build embeds no recipes%s (make recipes-fetch / recipes-local)",
			map[bool]string{true: " for " + fw, false: ""}[fw != ""])
	}
	for _, f := range firmwares {
		fmt.Fprintf(out, "firmware %s:\n", f)
		printFeatures(out, f, "  ")
	}
	return nil
}

// printFeatures lists fw's features and the rules for combining them.
func printFeatures(out io.Writer, fw, indent string) {
	m := bundle.Features()
	// A rule or variant naming none of fw's features (Bluetooth's on the
	// iPod with video) does not apply there.
	applies := func(names ...string) bool {
		return slices.ContainsFunc(m.For(fw), func(f bundle.Feature) bool { return slices.Contains(names, f.Name) })
	}
	for _, f := range m.Choosable(fw) {
		fmt.Fprintf(out, "%s%-10s %s\n%s%-10s %s\n", indent, f.Name, f.Title, indent, "", f.Description)
	}
	for v, spec := range m.Variants {
		if applies(spec.NeedsAny...) {
			fmt.Fprintf(out, "%s%-10s %s\n", indent, "+"+v, spec.Description)
		}
	}
	var rules []string
	for _, members := range m.Groups {
		if applies(members...) {
			rules = append(rules, "one of "+strings.Join(members, "/"))
		}
	}
	for f, others := range m.Excludes {
		if applies(f) && applies(others...) {
			rules = append(rules, f+" comes with "+strings.Join(others, "/"))
		}
	}
	for v, spec := range m.Variants {
		if applies(spec.NeedsAny...) {
			rules = append(rules, "+"+v+" needs "+strings.Join(spec.NeedsAny, "/"))
		}
	}
	sort.Strings(rules)
	full := m.Presets[bundle.DefaultProfile][fw]
	switch {
	case fw == device.VideoFirmware:
		fmt.Fprintf(out, "%sThe iPod with video 5.5G, command line only: `sudo wheelhouse install --fw %s "+
			"--dry-run`.\n", indent, fw)
	case len(rules) > 0:
		fmt.Fprintf(out, "%sCombine with \"+\" (%s), e.g. `wheelhouse install --profile bt+flac+clicker`.\n",
			indent, strings.Join(rules, "; "))
	}
	fmt.Fprintf(out, "%s%s (the default) = %s; core = none of them.\n", indent, bundle.DefaultProfile,
		strings.Join(full, "+"))
	for _, f := range m.For(fw) {
		if slices.Contains(bundle.AlwaysOn, f.Name) {
			fmt.Fprintf(out, "%sEvery install also carries %s: %s\n", indent, f.Name, f.Description)
		}
	}
}

// describeBluewheel names the bluewheel build an iPod reports: "bluewheel
// v0.2.0", "bluewheel v0.1.2+dev-1b4e264, a development build".
func describeBluewheel(info device.DeviceInfo) string {
	s := "bluewheel " + orUnknown(info.BluewheelVersion)
	if info.BluewheelDevelopment() {
		s += ", a development build"
	}
	return s
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func stepFlashOSOS(st *state) error {
	// Normally built (and hash-gated) at the end of step 2; this is the
	// fallback for a caller that skipped it.
	outMSE := st.bundle
	if outMSE == nil {
		st.ui.Info("assembling the firmware bundle from the recipe (" + st.recipe.String() + ")")
		var err error
		outMSE, err = st.recipe.build(st.osos, st.mse, st.donor)
		if err != nil {
			return err
		}
	}
	if err := recheck(st.bound, device.KindClassic, device.ModeDisk); err != nil {
		return fmt.Errorf("%w; the custom firmware was not flashed", err)
	}
	// Flashing and the restart that finishes it are one write: endWrite
	// comes after stepFinalReboot (or when the flow ends on an error).
	if err := beginWrite(st.ui); err != nil {
		return err
	}
	return st.dev.FlashBundle(outMSE, func(p int) { st.ui.Progress("Flashing", float64(p)/100) })
}

func stepFinalReboot(st *state) error {
	st.ui.Info("finalizing and ejecting (the iPod restarts into the custom firmware)...")
	defer endWrite(st.ui)
	err := st.dev.Reboot()
	st.flashed = err == nil
	return err
}

func stepDone(st *state) error {
	if err := stepVerify(st); err != nil {
		return err
	}
	recordPatched(st.ui, st.info, "install", st.of, st.recipe.profile)
	st.ui.Info("Custom firmware installed. Later changes can use Update, which skips DFU " +
		"and the bootloader patch.")
	return nil
}

// ReadIPodInfo reads a connected iPod's SysInfoExtended without disturbing
// it: through the system's SCSI layer, so the usb-storage driver and the
// desktop's mount stay as they are. It fails (device.ErrNoIPodSG, or a
// permission error until `wheelhouse setup-usb`) rather than take over USB.
//
// With more than one iPod connected it refuses (device.SeveralIPodsError):
// which one's details these are could not be told.
func ReadIPodInfo() (device.DeviceInfo, []byte, error) {
	if list, ok := listIPods(); ok {
		if err := device.SeveralIPods(list); err != nil {
			return device.DeviceInfo{}, nil, err
		}
	}
	node, err := device.FindIPodSG()
	if err != nil {
		return device.DeviceInfo{}, nil, err
	}
	return device.ReadSysInfoSG(node)
}

// DetectIPod waits for an iPod in disk mode and reads its identity (SCSI
// INQUIRY only; the disk-mode interface is claimed meanwhile, so the
// desktop's mount of the iPod drops until it is released). For front ends
// that show the model and its profiles before an install.
func DetectIPod(ui UI) (device.DeviceInfo, error) {
	d := newDevice(ui, nil)
	defer d.Close()
	if err := d.WaitDiskMode(); err != nil {
		return device.DeviceInfo{}, err
	}
	info, err := d.Identify()
	if err != nil {
		return device.DeviceInfo{}, err
	}
	ui.Detected(info)
	return info, nil
}

// ProfilesFor lists the embedded profiles for the firmware detected on an
// iPod, or the reason it can't be installed on.
func ProfilesFor(info device.DeviceInfo) (string, []bundle.ProfileInfo, error) {
	fw, err := device.ResolveDetected("", info)
	if err != nil {
		return "", nil, err
	}
	profiles := bundle.EmbeddedProfiles(fw)
	if len(profiles) == 0 {
		return fw, nil, fmt.Errorf("this build of wheelhouse has no profiles for firmware %s", fw)
	}
	return fw, profiles, nil
}
