// SPDX-License-Identifier: GPL-3.0-or-later

// Package flow is the OS-agnostic guided install state machine. It owns
// the install's steps (Steps), drives the device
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
	Profile   string // embedded recipe profile; empty = bundle.DefaultProfileFor

	// IPodGUID is the FireWire GUID of the iPod a front end has already
	// read (its start page: SysInfoExtended) and chosen Firmware for: the
	// install binds to it and doesn't read the model again; the model is
	// still checked before anything firmware-specific is flashed. Ignored
	// without Firmware. Empty (the command line): step 1 reads the iPod.
	IPodGUID string

	// Erase: what the user already said about erasing the music partition,
	// should the firmware not fit the firmware partition (planData).
	Erase Erase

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

// FlashOSOSOptions drives FlashOSOS (the flash, restart and check only).
type FlashOSOSOptions struct {
	RecipeDir string // development override: a bluewheel --emit-recipe dir
	Firmware  string // empty = default supported firmware
	Profile   string // embedded recipe profile; empty = bundle.DefaultProfileFor
	Erase     Erase  // as in Options
}

// recipeSource is where the OSOS recipe comes from: a --recipe dir
// (development) or the one embedded in this binary for fw/profile.
type recipeSource struct {
	dir, fw, profile string
	// off: the bits of the plugins switched off on the iPod, which a base's
	// install keeps so (bundle.LoadedRecipe.KeepOff; keepOff).
	off uint64
}

func newRecipeSource(dir, fw, profile string) recipeSource {
	if profile == "" {
		profile = bundle.DefaultProfileFor(fw)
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
		lr, err := bundle.LoadRecipeDir(r.dir)
		if err == nil && lr.Plugins != nil {
			// A base's recipe dir: the profile names the plugins
			// ("base+bt+clicker"; another profile is its preset or
			// features as plugins).
			spec := r.profile
			if !bundle.IsBaseSpec(spec) {
				spec = bundle.BaseProfile + "+" + spec
			}
			err = lr.SelectSpec(spec)
		}
		if err == nil {
			_, err = lr.KeepOff(r.off)
		}
		return lr, err
	}
	lr, err := bundle.LoadEmbedded(r.fw, r.profile)
	if err == nil {
		_, err = lr.KeepOff(r.off)
	}
	return lr, err
}

// keepOff is what of the plugins on the iPod (info) its next install
// keeps switched off: those installed but not loaded (sysinfo's two keys),
// unless its last start failed (BluewheelFailed: a plugin that failed, or
// a safe start, left out plugins the user didn't switch off), when every
// plugin goes on. It tells the user which stay off, of those src puts
// there (none without the Plugins menu).
func keepOff(ui UI, src *recipeSource, info device.DeviceInfo) {
	src.off = 0
	if info.BluewheelOff == 0 {
		return
	}
	if info.BluewheelFailed != "" {
		ui.Info("The iPod's last start left plugins out: every plugin goes on switched on.")
		return
	}
	src.off = info.BluewheelOff
	if lr, err := src.load(); err == nil && lr.Off != 0 {
		ui.Info("Switched off on the iPod, and kept so: " +
			strings.ReplaceAll(bundle.Features().IdleName(lr.Off), "+", ", ") + ".")
	}
}

// donors lists the pieces of another firmware the install copies, as the
// device layer decrypts and caches them: the recipe's (lba48 on 1.1.2 and 2.0.1),
// then those of freeboot's Disk Mode patch that the recipe doesn't have
// (diskPatch; today the same pieces).
func (r recipeSource) donors() ([]device.DonorRange, error) {
	slices, fw, offset, err := r.donorSlices()
	if err != nil {
		return nil, err
	}
	var ranges []device.DonorRange
	for _, s := range slices {
		ranges = append(ranges, device.DonorRange{Firmware: fw, Offset: offset(s),
			Size: int(s.Size), SHA256: s.SHA256})
	}
	return ranges, nil
}

// donorSlices is donors() as slices, with the donor firmware and the
// slice -> file offset map.
func (r recipeSource) donorSlices() ([]bundle.DonorSlice, string, func(bundle.DonorSlice) int, error) {
	lr, err := r.load()
	if err != nil {
		return nil, "", nil, err
	}
	fw, slices, op := lr.Donor()
	offset := func(s bundle.DonorSlice) int { return 0 }
	if op != nil {
		offset = op.FileOffset
	}
	dp, err := r.diskPatch(lr)
	if err != nil {
		return nil, "", nil, err
	}
	if dp != nil {
		if dp.DonorFirmware != fw || dp.DonorLoad != op.DonorLoad {
			return nil, "", nil, fmt.Errorf("freeboot's Disk Mode patch wants %s donor pieces, the recipe %s",
				dp.DonorFirmware, fw)
		}
		have := map[bundle.DonorSlice]bool{}
		for _, s := range slices {
			have[s] = true
		}
		for _, s := range dp.Slices() {
			if !have[s] {
				slices = append(slices, s)
				have[s] = true
			}
		}
	}
	return slices, fw, offset, nil
}

// diskPatch is freeboot's Disk Mode lba48 patch for the recipe's firmware
// (third_party/freeboot's disk_lba48*.json) when this install puts it into
// install.dfu: a 1.1.2 or 2.0.1 recipe with the lba48 op (the 2.0.4 pieces
// are fetched anyway); else nil.
func (r recipeSource) diskPatch(lr *bundle.LoadedRecipe) (*bundle.DiskPatch, error) {
	if lr.Recipe.LBA48 == nil {
		return nil, nil
	}
	return bundle.DiskPatchFor(lr.Firmware)
}

// donorBytes maps the donor pieces (in donors() order) to their slices.
func (r recipeSource) donorBytes(donor [][]byte) (bundle.DonorBytes, error) {
	slices, _, _, err := r.donorSlices()
	if err != nil {
		return nil, err
	}
	if len(slices) == 0 {
		return nil, nil
	}
	if len(donor) != len(slices) {
		return nil, fmt.Errorf("the install needs %d donor pieces, have %d", len(slices), len(donor))
	}
	pieces := bundle.DonorBytes{}
	for i, sl := range slices {
		pieces[sl.Source] = donor[i]
	}
	return pieces, nil
}

// build applies the recipe to the stock inputs and the donor pieces (in
// donors() order); every hash gate runs in bundle.BuildBundleDonor.
func (r recipeSource) build(osos, mse []byte, donor [][]byte) ([]byte, error) {
	lr, err := r.load()
	if err != nil {
		return nil, err
	}
	pieces, err := r.donorBytes(donor)
	if err != nil {
		return nil, err
	}
	return bundle.BuildBundleDonor(lr, osos, mse, pieces)
}

// diskBlob is the blob that lets install.dfu put lba48 into the NOR `disk`
// image (button Disk Mode) on a stock ONB, built from freeboot's
// definition and the donor pieces step 3 decrypted: nil when this install
// doesn't carry it (diskPatch).
func (r recipeSource) diskBlob(donor [][]byte) ([]byte, error) {
	lr, err := r.load()
	if err != nil {
		return nil, err
	}
	dp, err := r.diskPatch(lr)
	if err != nil || dp == nil {
		return nil, err
	}
	pieces, err := r.donorBytes(donor)
	if err != nil {
		return nil, err
	}
	return dp.Blob(pieces)
}

// requestedFirmware is the firmware the user asked for: --fw, else
// $WHEELHOUSE_FW, else "" (autodetect from the iPod).
func requestedFirmware(explicit string) string {
	if explicit == "" {
		explicit = osGetenv("WHEELHOUSE_FW")
	}
	return explicit
}

// The device calls the install's first steps make, replaceable in tests.
var (
	identifyDevice = (*device.Device).Identify
	readWaitDisk   = (*device.Device).WaitDiskMode
	enterWaitDFU   = device.WaitDFU
)

// enterDFUWait is how long the install waits for the iPod in DFU mode.
var enterDFUWait = 2 * time.Minute

// identifyInfo reads the iPod's model over an open disk-mode handle and
// picks the firmware: the detected one, or the requested one if it matches
// the hardware (device.ResolveDetected refuses a mismatch). It returns what
// the iPod reported too.
func identifyInfo(ui UI, d *device.Device, requested string) (device.DeviceInfo, string, error) {
	info, err := identifyDevice(d)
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

	// FromDFU restores through DFU mode (restoreFromDFU) even though the
	// iPod is connected in disk mode: the user is asked to put it into DFU.
	// Without it, an iPod found in DFU (or in Apple's recovery loader) is
	// restored from DFU, and one in disk mode from disk mode.
	FromDFU bool

	// Erase: what the user already said about erasing the music partition,
	// should the firmware not fit the firmware partition (planData).
	Erase Erase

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
	identified bool   // st.of was read off the iPod (step 1, or a front end's start page)
	info       device.DeviceInfo // the iPod, once read in disk mode
	of         string // firmware identity, e.g. "2.0.4"
	osos  []byte   // decrypted stock OSOS
	mse   []byte   // stock firmware bundle
	donor [][]byte // donor pieces the recipe copies (lba48), in recipeSource.donors() order

	bundle []byte // pre-built patched bundle; nil = build in stepFlashOSOS
	inDFU  bool   // the iPod is (or was seen) in DFU: a stop or a failure says how to restart it
	flashed bool  // the custom firmware is flashed: a stop says so
	plan      dataPlan // the firmware and music partitions (planData, at the flash)
	restarted bool     // stepVerify saw the iPod back in disk mode
}

// Steps is the install, one step per thing the user sees happen: the
// model read (in disk mode), then DFU mode, then the rest.
var Steps = []Step{
	{"Read the iPod", stepReadIPod},
	{"Put the iPod into DFU mode", stepEnterDFU},
	{"Get and decrypt Apple's firmware", stepExtract},
	{"Install the bootloader patch", stepInstallONB},
	{"Restart into Apple's firmware", stepWaitOSOS},
	{"Flash the custom firmware", stepFlashOSOS},
	{"Restart", stepFinalReboot},
	{"Check that it started", stepDone},
}

// Run executes the guided flow, reporting each step to ui. Its error says
// whether anything was written to the iPod (Written, OutcomeNote).
func Run(ui UI, opts Options) error {
	beginRun()
	inDFU := false
	err := install(ui, opts, &inDFU)
	return ended(err, inDFU)
}

func install(ui UI, opts Options, inDFU *bool) error {
	if device.VideoSupport && opts.Firmware == device.VideoFirmware {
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
	// Before anything is asked of the iPod: step 4 sends the installer.
	if err := device.CheckInstallDFU(); err != nil {
		return err
	}
	st := &state{ui: ui, opts: opts, recipe: src, requested: requested, bound: newClassic()}
	startFlow(ui)
	defer endFlow(ui)
	defer func() { st.dev.Close() }()
	defer func() { *inDFU = st.inDFU }()
	for i, s := range Steps {
		err := checkAbort()
		if err == nil {
			ui.Step(i+1, len(Steps), s.Name)
			err = s.Do(st)
		}
		if errors.Is(err, ErrAborted) {
			// Steps 1-3 write nothing; step 4 is the bootloader patch.
			switch {
			case st.flashed:
				return stoppedAs(err, stoppedFlashed)
			case i == 0 && !st.inDFU:
				return stoppedAs(err, stoppedNothing)
			case i < 4:
				return stoppedAs(err, stoppedInDFU)
			}
			return stoppedAs(err, stoppedPatched)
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
	Profile   string // features (bundle.Manifest.Resolve); empty = bundle.DefaultProfileFor
	// Freebooted: the user says the iPod has the patched bootloader,
	// though wheelhouse didn't install it here (KnownBootloader).
	Freebooted bool
	// CacheOnly: fail instead of entering DFU when the decrypted firmware
	// is not cached (flash-osos).
	CacheOnly bool
	// Erase: as in Options.
	Erase Erase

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
	beginRun()
	inDFU := false
	err := update(ui, opts, &inDFU)
	return ended(err, inDFU)
}

func update(ui UI, opts UpdateOptions, inDFU *bool) error {
	if device.VideoSupport && opts.Firmware == device.VideoFirmware {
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
		Profile: opts.Profile, Erase: opts.Erase}, dev: newDevice(ui, bound), bound: bound, requested: opts.Firmware}
	startFlow(ui)
	defer endFlow(ui)
	defer func() { st.dev.Close() }()
	defer func() { *inDFU = st.inDFU }()
	if err := updateSteps(st, opts); err != nil {
		if errors.Is(err, ErrAborted) {
			switch {
			case st.flashed:
				return stoppedAs(err, stoppedFlashed)
			case st.inDFU:
				return stoppedAs(err, stoppedInDFU)
			}
			return stoppedAs(err, stoppedNothing)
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
		return fmt.Errorf("update: %w", plainTimeout(ui, err, textNoDiskMode))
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
	keepOff(ui, &src, info)
	st.recipe, st.of, st.info, st.identified = src, fw, info, true

	ui.Step(2, total, UpdateSteps[1].Name+" "+fw)
	ranges, err := src.donors()
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	in, err := device.LoadCachedFirmware(fw, ranges)
	switch {
	case err == nil:
		ui.Info("Apple's firmware is ready (saved from an earlier run).")
	case (errors.Is(err, device.ErrOsosNotCached) || errors.Is(err, device.ErrDonorNotCached)) && !opts.CacheOnly:
		if in, err = decryptForUpdate(st, fw, ranges); err != nil {
			return fmt.Errorf("update: %w", err)
		}
	default:
		return fmt.Errorf("update: %w", err)
	}
	st.osos, st.mse, st.donor = in.Osos, in.MSE, in.Donor
	ui.Info("Building the custom firmware…")
	if st.bundle, err = src.build(st.osos, st.mse, st.donor); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	ui.Info("Custom firmware built and checked.")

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
	if err := st.afterRestart(); err != nil {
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
	ui.Info("Apple's firmware has to be prepared on the iPod once, in DFU mode. Nothing is " +
		"written to the iPod.")
	ui.Instruct("Put the iPod into DFU mode: hold Menu+Select about 8 seconds, until the screen goes blank.")
	dev, err := device.WaitDFU(enterDFUWait, st.bound)
	if err != nil {
		return nil, plainTimeout(ui, err, textNoDFU)
	}
	dev.Log = ui.Info
	st.dev = dev
	st.inDFU = true
	warned := false
	in, err := dev.DownloadFirmware(fw, ranges, func(fraction float64) {
		if fraction < 1 && !warned {
			ui.Info("Preparing Apple's firmware on the iPod: about 5 minutes, only this once.")
			warned = true
		}
		if warned {
			ui.Progress("Preparing", fraction)
		}
	})
	if err != nil {
		return nil, err
	}
	// Restart the iPod into its firmware ourselves (the watchdog, through
	// the same exploit), rather than asking for Menu+Select; ask only if
	// that fails or the iPod doesn't come back.
	manual := func() {
		ui.Instruct("Done. Now restart the iPod: hold Menu+Select until the Apple logo appears, " +
			"then let go. Keep it connected.")
	}
	restartErr := dev.RestartFromDFU()
	dev.Close()
	st.inDFU = false
	if restartErr != nil {
		ui.Info("Done, but the iPod couldn't be restarted automatically.")
		manual()
	} else {
		ui.Info("Done; the iPod restarts.")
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
		Profile: opts.Profile, Freebooted: true, CacheOnly: true, Erase: opts.Erase})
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
	switch err := device.CheckInstallDFU(); {
	case err == nil:
		fmt.Fprintf(out, "  [ok] install.dfu (freeboot ONB installer): %d bytes\n", len(device.InstallDFUBytes()))
	case errors.Is(err, device.ErrNoInstaller):
		fmt.Fprintln(out, "  [--] install.dfu (freeboot ONB installer): none in this build (make installer)")
	default:
		fmt.Fprintf(out, "  [X ] install.dfu (freeboot ONB installer): %v\n", err)
	}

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

// The instructions and timeouts of the install's first two steps, in
// people's words (the command line's too).
const (
	instructRead = "Keep the iPod connected as it is: its model is read first; don't press anything yet."
	instructDFU  = "Now hold Menu+Select about 8 seconds, until the screen goes blank."
	// instructConnectDFU: no iPod was connected when the install started.
	instructConnectDFU = "Connect the iPod, then hold Menu+Select about 8 seconds, until the screen goes blank."
	textNoDFU          = "the iPod didn't appear in DFU mode within 2 minutes: hold Menu+Select " +
		"about 8 seconds, until the screen goes blank, with the iPod connected to this computer"
	textNoDiskMode = "the iPod didn't appear in disk mode within a minute: connect it with its " +
		"firmware running (its menu on the screen)"
	textLostDiskMode = "the iPod left disk mode before its model was read, and didn't come back " +
		"within a minute: connect it with its menu on the screen, then try again"
)

// stepReadIPod reads the iPod's model in disk mode, before DFU hides it,
// and fixes the firmware: the detected one (or the requested one if the
// hardware runs it). An iPod already in DFU, or put into DFU while it is
// read (its user quicker than the instructions), or none connected, goes
// on with the requested or default firmware: stepWaitOSOS checks the
// model before anything firmware-specific is flashed. Never waits for disk
// mode once the iPod is in DFU. A front end that already read the iPod
// (Options.IPodGUID) skips the read.
func stepReadIPod(st *state) error {
	ui := st.ui
	if err := onlyOneIPod(true); err != nil {
		return err
	}
	if st.opts.IPodGUID != "" && st.requested != "" {
		return st.alreadyRead()
	}
	diskMode, dfu := present()
	switch {
	case dfu:
		st.inDFU = true
		ui.Info("The iPod is already in DFU mode.")
		return st.assumeFirmware()
	case !diskMode:
		ui.Info("No iPod connected yet.")
		return st.assumeFirmware()
	}
	ui.Instruct(instructRead)
	ui.Info("Reading the iPod's model…")
	for try := 0; ; try++ {
		d := newDevice(ui, st.bound)
		d.StopInDFU = true
		err := readWaitDisk(d)
		var fw string
		var info device.DeviceInfo
		if err == nil {
			info, fw, err = identifyInfo(ui, d, st.requested)
		}
		d.Close()
		switch {
		case err == nil:
			if err := st.useFirmware(fw); err != nil {
				return err
			}
			keepOff(ui, &st.recipe, info)
			st.identified = true
			return nil
		case errors.Is(err, device.ErrInDFU):
			st.inDFU = true
			ui.Info("The iPod is in DFU mode already.")
			return st.assumeFirmware()
		case try == 0 && leftDiskMode(err):
			// Most likely on its way into DFU: look for it again, in disk
			// mode or in DFU.
			ui.Info("The iPod disconnected while it was read; looking for it again…")
			continue
		case try > 0:
			return plainTimeout(ui, err, textLostDiskMode)
		}
		return plainTimeout(ui, err, textNoDiskMode)
	}
}

// leftDiskMode: the read failed (err) because the iPod is no longer in
// disk mode, not for what it said or for another iPod.
func leftDiskMode(err error) bool {
	for _, not := range []error{ErrAborted, device.ErrSeveralIPods, device.ErrOtherIPod, device.ErrTimedOut} {
		if errors.Is(err, not) {
			return false
		}
	}
	if list, ok := listIPods(); ok {
		return len(list) == 0 || list[0].Mode != device.ModeDisk
	}
	diskMode, _ := present()
	return !diskMode
}

// alreadyRead is stepReadIPod for an iPod a front end has read: bound to
// its FireWire GUID (and, found in disk mode, its USB port) with the
// firmware chosen for it. Another iPod in disk mode is refused here.
func (st *state) alreadyRead() error {
	fw, err := device.ResolveFirmware(st.requested)
	if err != nil {
		return err
	}
	st.bound.Serial = st.opts.IPodGUID
	if list, ok := listIPods(); ok && len(list) == 1 {
		switch p := list[0]; p.Mode {
		case device.ModeDisk:
			if _, err := st.bound.Check(list, device.KindClassic, device.ModeDisk); err != nil {
				return err
			}
			st.bound.Bind(p)
		case device.ModeDFU:
			st.inDFU = true
		}
	}
	if err := st.useFirmware(fw); err != nil {
		return err
	}
	st.identified = true
	st.ui.Info("Model already read: Apple's firmware " + fw + ".")
	return nil
}

// assumeFirmware fixes the firmware without the model: the requested one,
// else the default.
func (st *state) assumeFirmware() error {
	fw, err := device.ResolveFirmware(st.requested)
	if err != nil {
		return err
	}
	if err := st.useFirmware(fw); err != nil {
		return err
	}
	st.ui.Info("Using Apple's firmware " + fw + "; the iPod's model is confirmed before the " +
		"custom firmware is flashed.")
	return nil
}

// stepEnterDFU waits for the iPod in DFU mode (bound to the USB port it
// was seen on). An iPod already there is taken as it is.
func stepEnterDFU(st *state) error {
	ui := st.ui
	if !ipodInDFU() {
		if connected() {
			ui.Instruct(instructDFU)
		} else {
			ui.Instruct(instructConnectDFU)
		}
		ui.Info("waiting for the iPod in DFU mode…")
	}
	dev, err := enterWaitDFU(enterDFUWait, st.bound)
	if err != nil {
		// An iPod with video has no DFU mode (Menu+Select only resets it):
		// say what is connected.
		if verr := onlyOneIPod(true); verr != nil {
			return verr
		}
		return plainTimeout(ui, err, textNoDFU)
	}
	dev.Log = ui.Info
	st.dev = dev
	st.inDFU = true
	if via := dev.Via(); via != "" && via != "libusb" {
		ui.Info("Using " + via + ".")
	}
	ui.Info("iPod in DFU mode")
	return nil
}

// ipodInDFU and connected look at the bus: the lone iPod is in DFU mode;
// an iPod is connected at all.
func ipodInDFU() bool {
	if list, ok := listIPods(); ok {
		return len(list) == 1 && list[0].Mode == device.ModeDFU
	}
	_, dfu := present()
	return dfu
}

func connected() bool {
	if list, ok := listIPods(); ok {
		return len(list) > 0
	}
	diskMode, dfu := present()
	return diskMode || dfu
}

func stepExtract(st *state) error {
	ui := st.ui
	// NOTE: no up-front Haxdfu here — install.dfu (step 4) must run
	// in standard DFU. DownloadFirmware only Haxdfus on cache miss
	// (where we really do need to decrypt via the recovery-entry
	// payload); the user is then asked to re-enter DFU before step 4
	// so the ONB installer runs against the stock DFU loader.
	of := st.of // fixed in step 1 (detected, chosen or the default)

	ranges, err := st.recipe.donors()
	if err != nil {
		return err
	}
	if len(ranges) > 0 {
		ui.Info("Also using parts of Apple's firmware " + ranges[0].Firmware + ".")
	}
	warned := false
	in, err := st.dev.DownloadFirmware(of, ranges, func(fraction float64) {
		if fraction < 1.0 && !warned {
			// A real on-device decrypt is running (the cache-hit path
			// never sees this).
			ui.Info("Preparing Apple's firmware on the iPod: about 5 minutes, only this once.")
			warned = true
		}
		if warned {
			ui.Progress("Preparing", fraction)
		}
	})
	if err != nil {
		return err
	}
	st.mse, st.osos, st.donor = in.MSE, in.Osos, in.Donor
	if !in.Haxed {
		ui.Info("firmware loaded from the cache (no on-device decrypt needed)")
	}
	// The bootloader installer (step 4) runs only from plain DFU. The
	// decrypt leaves the iPod in haxed DFU, and so may an earlier run that
	// stopped after it: put it back into plain DFU now, before anything is
	// sent -- in its memory (RestorePlainDFU), or, where that doesn't work,
	// by the user.
	if in.Haxed || st.dev.Haxed() {
		if err := st.dev.RestorePlainDFU(); err != nil {
			ui.Info("The iPod needs a fresh start in DFU mode.")
			if err := st.reenterDFU("Unplug the iPod, hold Menu+Select about 8 seconds until the " +
				"screen goes blank, then plug it back into the same USB port."); err != nil {
				return err
			}
		}
	}

	// Build + hash-gate the patched bundle now, before step 4 writes
	// anything to the device: a bad recipe or input fails here instead
	// of after the ONB is already patched.
	ui.Info("Building the custom firmware…")
	st.bundle, err = st.recipe.build(st.osos, st.mse, st.donor)
	if err != nil {
		return err
	}
	ui.Info("Custom firmware built and checked.")
	return nil
}

// reenterDFU has the user take the iPod out of haxed DFU and back into
// plain DFU (instruct), and waits for it on the same USB port.
func (st *state) reenterDFU(instruct string) error {
	ui := st.ui
	st.dev.Close()
	ui.Instruct(instruct)
	dev, err := device.WaitDFUReentry(dfuReentryWait, st.bound)
	if err != nil {
		return err
	}
	dev.Log = ui.Info
	st.dev = dev
	ui.Info("iPod back in DFU mode")
	return nil
}

func stepInstallONB(st *state) error {
	// The embedded universal freeboot install.dfu patches the ONB itself,
	// identifying the firmware on-device; wheelhouse only sends it.
	if err := recheck(st.bound, device.KindClassic, device.ModeDFU); err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	// lba48 on 1.1.2 and 2.0.1: the same patch for the disk image button Disk
	// Mode runs, which the installer applies on a stock ONB of the two.
	blob, err := st.recipe.diskBlob(st.donor)
	if err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	if blob != nil {
		st.ui.Info("Sending the bootloader patch to the iPod, with the large-disk fix for Disk Mode…")
	} else {
		st.ui.Info("Sending the bootloader patch to the iPod…")
	}
	if err := beginWrite(st.ui); err != nil {
		return err
	}
	defer endWrite(st.ui)
	return st.dev.SendInstallDFU(blob)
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
	// The flash (step 6) is the first firmware-specific write: confirm the model now.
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
		if !device.VideoSupport {
			return device.VideoUnsupported(info.Model)
		}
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

// SyncClockCLI is `wheelhouse sync-clock`: in disk mode, the iPod
// classic's clock is set to this computer's local time (device.SyncClock)
// and read back, without writing anything else.
func SyncClockCLI(out io.Writer) error {
	list, known := listIPods()
	if known && len(list) > 1 {
		return fmt.Errorf("%d iPods are connected; connect only the one to set", len(list))
	}
	if known && len(list) == 1 && list[0].Kind == device.KindVideo {
		return errors.New("an iPod with video has no clock command over USB; set it on the iPod")
	}
	fmt.Fprintln(out, "==> Wait for the iPod in disk mode")
	d := &device.Device{Log: func(s string) { fmt.Fprintln(out, "    "+s) }}
	if err := d.WaitDiskMode(); err != nil {
		return err
	}
	defer d.Close()
	before, after, drift, err := d.SyncClock()
	if err != nil {
		return err
	}
	host := time.Now()
	_, offset := host.Zone()
	fmt.Fprintf(out, "    iPod had:      %s\n", device.FormatClock(before))
	fmt.Fprintf(out, "    set to:        this computer's %s (UTC%+.2g, DST %v)\n",
		host.Format("2006-01-02 15:04:05"), float64(offset)/3600, host.IsDST())
	fmt.Fprintf(out, "    iPod now has:  %s\n", device.FormatClock(after))
	if drift > device.ClockTolerance {
		return fmt.Errorf("the iPod's clock reads %s off this computer's time", drift.Round(time.Second))
	}
	fmt.Fprintln(out, "Done. If the iPod shows another time, check its time zone and "+
		"daylight saving setting (Settings > Date & Time): it shows the time in its own zone.")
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
		where := modeName(p.Mode)
		if p.Port != "" {
			where += ", USB port " + p.Port
		}
		fmt.Fprintf(out, "==> %s (%s)\n", p, where)
		if device.NoSerial(p.Mode) {
			fmt.Fprintln(out, "    model:      can't be read in "+modeName(p.Mode))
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
			if !device.VideoSupport {
				fmt.Fprintf(out, "    details:    %v\n", device.VideoUnsupported(infos[i].info.Model))
				continue
			}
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
		fmt.Fprintf(out, "    bootloader: patch %s\n", recordSays(b))
	}
	if title, note := failed(info, info.Firmware); title != "" {
		fmt.Fprintf(out, "    FAILED:     %s. %s\n", title, note)
	}
	if info.BootloaderDisk {
		fmt.Fprintln(out, "    disk mode:  the bootloader's own: if the iPod stopped while starting, hold Menu+Select")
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
	fmt.Fprintf(out, "    install:    supported; to see what you can install: `wheelhouse profiles --fw %s`\n", fw)
}

// Profiles prints what this build can install on fw ("" = every
// firmware it has recipes for): the features, how to combine them, and
// the presets.
func Profiles(out io.Writer, fw string) error {
	if fw != "" && (!device.VideoSupport || fw != device.VideoFirmware) {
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
		printPlugins(out, f, "  ")
	}
	return nil
}


// printPlugins says how a firmware this build installs as plugins
// (bundle.UsesPlugins) takes the features (`wheelhouse profiles`).
func printPlugins(out io.Writer, fw, indent string) {
	p := bundle.EmbeddedPlugins(fw, bundle.BaseProfile)
	if p == nil {
		return
	}
	var dev []string
	for _, name := range bundle.DeveloperPlugins {
		if f, ok := p.Plugin(name); ok {
			dev = append(dev, name+" ("+f.Title+")")
		}
	}
	fmt.Fprintf(out, "%sOn %s the features are plugins of one base firmware, each a file it loads; "+
		"Settings > Plugins switches them on the iPod.", indent, fw)
	if len(dev) > 0 {
		fmt.Fprintf(out, " For developers also %s.", strings.Join(dev, ", "))
	}
	fmt.Fprintln(out)
}

// printFeatures lists fw's features and the rules for combining them
// (`wheelhouse profiles`).
func printFeatures(out io.Writer, fw, indent string) {
	m := bundle.Features()
	// A rule or variant naming none of fw's features (Bluetooth's on the
	// iPod with video) does not apply there.
	features := bundle.InstallFeatures(fw)
	variants := bundle.InstallVariants(fw)
	applies := func(names ...string) bool {
		return slices.ContainsFunc(features, func(f bundle.Feature) bool { return slices.Contains(names, f.Name) })
	}
	for _, f := range features {
		fmt.Fprintf(out, "%s%-10s %s\n%s%-10s %s\n", indent, f.Name, f.Title, indent, "", f.Description)
	}
	for v, spec := range variants {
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
	for v, spec := range variants {
		if applies(spec.NeedsAny...) {
			rules = append(rules, "+"+v+" needs "+strings.Join(spec.NeedsAny, "/"))
		}
	}
	sort.Strings(rules)
	def := m.DefaultFor(fw)
	switch {
	case device.VideoSupport && fw == device.VideoFirmware:
		fmt.Fprintf(out, "%sThe iPod with video 5.5G, command line only: `sudo wheelhouse install --fw %s "+
			"--dry-run`.\n", indent, fw)
	case len(rules) > 0:
		fmt.Fprintf(out, "%sCombine with \"+\" (%s), e.g. `wheelhouse install --profile bt+formats+clicker`.\n",
			indent, strings.Join(rules, "; "))
	}
	fmt.Fprintf(out, "%s%s (the default) = %s; ", indent, def, strings.Join(m.Preset(def, fw), "+"))
	if def != bundle.FullProfile {
		full := m.Preset(bundle.FullProfile, fw)
		if bundle.UsesPlugins(fw) { // full is everything: the opt-in Plugins menu too
			full = bundle.PresetPlugins(bundle.FullProfile, fw)
		}
		fmt.Fprintf(out, "%s = %s; ", bundle.FullProfile, strings.Join(full, "+"))
	}
	fmt.Fprintf(out, "core = none of them.\n")
	for _, f := range m.For(fw) {
		if slices.Contains(bundle.AlwaysOn, f.Name) {
			fmt.Fprintf(out, "%sEvery install also carries %s: %s\n", indent, f.Name,
				bundle.PluginDescription(fw, f))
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
	// Normally built (and hash-gated) at the end of step 3; this is the
	// fallback for a caller that skipped it.
	outMSE := st.bundle
	if outMSE == nil {
		st.ui.Info("Building the custom firmware…")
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
	plan, err := planData(st.ui, st.dev, outMSE, st.opts.Erase)
	if err != nil {
		if errors.Is(err, ErrAborted) {
			return err
		}
		return fmt.Errorf("%w; the custom firmware was not flashed", err)
	}
	st.plan = plan
	if err := beginWrite(st.ui); err != nil {
		return err
	}
	if err := st.plan.recreatePartition(st.ui, st.dev); err != nil {
		return err
	}
	return st.dev.FlashBundle(outMSE, func(p int) { st.ui.Progress("Flashing", float64(p)/100) })
}

func stepFinalReboot(st *state) error {
	st.ui.Info("Finishing; the iPod restarts into the custom firmware…")
	defer endWrite(st.ui)
	err := st.dev.Reboot()
	st.flashed = err == nil
	return err
}

// afterRestart checks the music volume against the disk the new firmware
// shows (checkVolume), unless the flow just formatted the music partition.
func (st *state) afterRestart() error {
	if st.plan.fs != "" || len(st.bundle) == 0 {
		return nil
	}
	st.dev.Close()
	if !st.restarted {
		// a build that doesn't name itself: nothing waited for the restart yet
		st.ui.Info("Waiting for the iPod to restart, to check its music partition…")
		if err := waitRestartGone(); err != nil {
			return err
		}
	}
	return checkVolume(st.ui, st.bound, st.bundle[:min(len(st.bundle), 4096)], st.opts.Erase, "Update", false)
}

func stepDone(st *state) error {
	verr := stepVerify(st)
	if st.plan.fs != "" {
		// Whether or not the check passed: the music partition is gone.
		st.dev.Close()
		if err := st.plan.format(st.ui, st.bound, st.restarted); err != nil {
			if verr != nil {
				return fmt.Errorf("%w. Also: %v", verr, err)
			}
			return err
		}
	}
	if verr != nil {
		return verr
	}
	if err := st.afterRestart(); err != nil {
		return err
	}
	recordPatched(st.ui, st.info, "install", st.of, st.recipe.profile)
	st.ui.Info("Custom firmware installed. Next time, Update changes it without DFU mode.")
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
