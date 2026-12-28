// SPDX-License-Identifier: GPL-3.0-or-later

// Package device is wheelhouse's DFU / recovery-entry / USBMS-updater
// layer — ported from upstream wInd3x <https://github.com/freemyipod/wInd3x>
// (q3k, user890104, zizzy, d42; GPL-2.0-or-later) and modelled on
// bluewheel's already-device-tested Python port in `toolkit/wind3x.py`.
// Full attribution lives in the files that host the port.
//
// Stages 1 & 2 are pure-Go (no USB handle needed) and covered by unit
// tests on a scripted-fake ControlTransferer. Stage 3 adds the real
// libusb-1.0 cgo binding (Linux only today) and the live-device
// methods below. The 0xC6 USBMS updater path for FlashBundle still
// needs porting (bluewheel/flash.py as the reference; mirror flash.py
// in Go against /dev/sg* or libusb mass-storage transfers).
package device

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// Device is one connected iPod across the flow — in DFU until ONB
// flash, then (future) in disk mode for the 0xC6 USBMS updater.
type Device struct {
	ctx *USBContext
	dev *USBDevice // nil after Close
	fw  string     // firmware identity once IdentifyOF has run

	// Log receives status lines (e.g. the disk-mode settle wait); nil
	// prints them to stderr.
	Log func(string)

	// Bound is the iPod this run works on: WaitDiskMode opens only it,
	// refusing while more than one iPod is connected or another one is
	// (Binding.Check), and records what it learns of it. nil binds a new
	// one.
	Bound *Binding

	// StopInDFU: WaitDiskMode returns ErrInDFU as soon as the iPod is seen
	// in DFU mode, also while it settles, instead of waiting on for disk
	// mode (an install whose user put the iPod into DFU before its model
	// was read).
	StopInDFU bool

	// disk is the open disk-mode SCSI transport (WaitDiskMode): USB
	// mass storage over d.dev, or the OS's SCSI pass-through (Windows),
	// which diskClose releases.
	disk      SCSI
	diskClose func() error
}

func (d *Device) log(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if d != nil && d.Log != nil {
		d.Log(msg)
		return
	}
	fmt.Fprintln(os.Stderr, "    "+msg)
}

// Present reports which of the iPod's USB modes is on the bus right now,
// without claiming anything.
func Present() (diskMode, dfu bool) {
	if presentOnBus != nil {
		// Linux: from sysfs, which needs no access to the device.
		if diskMode, dfu, ok := presentOnBus(); ok {
			return diskMode, dfu
		}
	}
	ctx, err := NewUSBContext()
	if err != nil {
		return false, false
	}
	defer ctx.Close()
	if dev, err := ctx.OpenVIDPID(USBVendorID, USBMSProductID); err == nil {
		dev.Close()
		diskMode = true
	}
	if dev, err := ctx.OpenVIDPID(USBVendorID, USBProductDFU); err == nil {
		dev.Close()
		dfu = true
	}
	if !diskMode {
		// Where the system's storage driver owns the iPod (Windows),
		// libusb can't open it; its disk shows it is there.
		if _, err := FindIPodSG(); err == nil {
			diskMode = true
		}
	}
	return diskMode, dfu
}

// settle waits d for the iPod in disk mode to settle (WaitDiskMode). With
// d.StopInDFU it looks at the bus meanwhile: the iPod seen in DFU mode
// ends the wait with ErrInDFU, its disk-mode self (p, where the bus listed
// it: known) bound first, so that WaitDFU finds it on the same USB port.
func (d *Device) settle(wait time.Duration, b *Binding, p AttachedIPod, known bool) error {
	if !d.StopInDFU {
		return sleep(wait)
	}
	deadline := time.Now().Add(wait)
	for {
		if list, ok := attachedIPods(); ok && inDFU(list) {
			if known {
				b.Bind(p)
			}
			return ErrInDFU
		}
		left := time.Until(deadline)
		if left <= 0 {
			return nil
		}
		if left > waitPoll {
			left = waitPoll
		}
		if err := sleep(left); err != nil {
			return err
		}
	}
}

// binding is d.Bound, made on first use.
func (d *Device) binding() *Binding {
	if d.Bound == nil {
		d.Bound = &Binding{}
	}
	return d.Bound
}

// attachedLibusb lists the iPods in libusb's device list.
func attachedLibusb() ([]AttachedIPod, bool) {
	ctx, err := NewUSBContext()
	if err != nil {
		return nil, false
	}
	defer ctx.Close()
	return ctx.ListIPods(), true
}

// WaitDFUReentry waits for the user to take the iPod out of haxed DFU and
// put it back into standard DFU: first for the DFU device to leave the bus
// (unplugged or reset), then for it to come back (the bound iPod, b, as
// WaitDFU checks it: on the same USB port), then checks it is not still
// haxed. timeout covers the whole wait.
func WaitDFUReentry(timeout time.Duration, b *Binding) (*Device, error) {
	deadline := time.Now().Add(timeout)
	for {
		// A second iPod meanwhile: say so now, not after the wait.
		if list, ok := attachedIPods(); ok {
			if err := SeveralIPods(list); err != nil {
				return nil, err
			}
		}
		if _, dfu := Present(); !dfu {
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("WaitDFUReentry: the iPod stayed in haxed DFU for %s", timeout)
		}
		if err := sleep(250 * time.Millisecond); err != nil {
			return nil, err
		}
	}
	d, err := WaitDFU(time.Until(deadline), b)
	if err != nil {
		return nil, err
	}
	if s, err := GetStringDescriptor(d.dev, 2); err == nil && s == ProductStringHaxed {
		d.Close()
		return nil, errors.New("WaitDFUReentry: the iPod came back still in haxed DFU; unplug it and enter DFU again")
	}
	return d, nil
}

// WaitDFU blocks (up to timeout) for the bound iPod (b; nil binds a new
// one) to enumerate as a Classic in DFU (05ac:1223), opens it and claims
// interface 0. More than one iPod connected, another iPod in disk mode, or
// a DFU iPod on another USB port than b was seen on stops the wait
// (SeveralIPodsError, OtherIPodError): DFU has no serial number to tell
// iPods by. Where the system can't list iPods, the first DFU device is
// opened, as before.
func WaitDFU(timeout time.Duration, b *Binding) (*Device, error) {
	if b == nil {
		b = &Binding{}
	}
	ctx, err := NewUSBContext()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	late := func() error {
		return lateError("WaitDFU: no iPod in DFU (%04x:%04x) after %s",
			USBVendorID, USBProductDFU, timeout)
	}
	// The iPod there but not opening: a driver or access problem, which
	// waiting doesn't solve. A moment's grace (on Linux the device's
	// permissions are set just after it appears), then say so.
	var openErr error
	var failingSince time.Time
	cantOpen := func() error {
		return &OpenError{Mode: ModeDFU, PID: USBProductDFU, Err: openErr}
	}
	for {
		p, known, err := waitIPod(b, KindClassic, ModeDFU, deadline)
		if errors.Is(err, ErrNotAttached) {
			ctx.Close()
			if openErr != nil {
				return nil, cantOpen()
			}
			return nil, late()
		}
		if err != nil {
			ctx.Close()
			return nil, err
		}
		err = ctx.Rescan() // the bus as it is now (see Rescan)
		var dev *USBDevice
		if err == nil {
			dev, err = ctx.OpenAt(USBVendorID, USBProductDFU, p.Port) // p.Port "" (unknown): the first
		}
		if err != nil && known && p.Mode == ModeDFU {
			dev, err = openNative(USBProductDFU, err)
		}
		if err == nil {
			if cerr := dev.Claim(0); cerr != nil {
				dev.Close()
				ctx.Close()
				return nil, fmt.Errorf("WaitDFU: claim: %w", cerr)
			}
			if known {
				b.Bind(p)
			}
			return &Device{ctx: ctx, dev: dev, Bound: b}, nil
		}
		if known && p.Mode == ModeDFU {
			if openErr == nil {
				failingSince = time.Now()
			}
			openErr = err
			if time.Since(failingSince) > openGrace {
				ctx.Close()
				return nil, cantOpen()
			}
		}
		if time.Now().After(deadline) {
			ctx.Close()
			if openErr != nil {
				return nil, cantOpen()
			}
			return nil, late()
		}
		if err := sleep(250 * time.Millisecond); err != nil {
			ctx.Close()
			return nil, err
		}
	}
}

// errNoNativeDFU: this system opens the iPod through libusb only.
var errNoNativeDFU = errors.New("no system driver path here")

// openNative is the second way to the iPod (05ac:pid) where libusb
// couldn't open it (libusbErr): through the system's own driver (Windows:
// Apple's, which iTunes installs; openNativeDFU). The one-iPod rule holds:
// the caller has seen exactly one iPod on the bus. Both errors are kept.
func openNative(pid uint16, libusbErr error) (*USBDevice, error) {
	dev, err := openNativeDFU(pid)
	switch {
	case err == nil:
		return dev, nil
	case errors.Is(err, errNoNativeDFU):
		return nil, libusbErr
	}
	return nil, fmt.Errorf("%w; %v", libusbErr, err)
}

// Via names what the iPod was opened through: "libusb", or the system's
// driver ("Apple's driver").
func (d *Device) Via() string {
	if d == nil {
		return ""
	}
	return d.dev.Via()
}

// openGrace is how long a wait lets an iPod it sees fail to open before
// it reports why (OpenError).
var openGrace = 5 * time.Second

// ErrCantOpen is wrapped by OpenError.
var ErrCantOpen = errors.New("the iPod can't be opened")

// OpenError: the iPod is on the bus in the mode waited for (Mode, its
// product ID PID), but this program can't open it (Err): on Windows,
// neither through Apple's driver nor libusb (another program has it, or
// no driver it can use); elsewhere, USB access isn't set up for this user.
type OpenError struct {
	Mode string
	PID  uint16
	Err  error
}

func (e *OpenError) Unwrap() []error { return []error{ErrCantOpen, e.Err} }

func (e *OpenError) Error() string {
	what := "DFU mode"
	if e.Mode == ModeWTF {
		what = "Apple's recovery mode"
	}
	switch runtime.GOOS {
	case "windows":
		return fmt.Sprintf("the iPod is in %s, but it can't be opened, through Apple's driver (iTunes') "+
			"or libusb: close iTunes and anything else using the iPod, then try again; if it still "+
			"fails, unplug the iPod, plug it back in and put it into %s again (%v)",
			what, what, e.Err)
	case "linux":
		return fmt.Sprintf("the iPod is in %s, but this user can't open it: USB access isn't set up "+
			"(`wheelhouse setup-usb`, or run as root), then try again (%v)", what, e.Err)
	}
	return fmt.Sprintf("the iPod is in %s, but it can't be opened (%v)", what, e.Err)
}

// Close releases the device and the USB context.
func (d *Device) Close() error {
	if d == nil {
		return nil
	}
	var firstErr error
	if d.diskClose != nil {
		if err := d.diskClose(); err != nil {
			firstErr = err
		}
		d.diskClose = nil
	}
	d.disk = nil
	if d.dev != nil {
		if err := d.dev.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		d.dev = nil
	}
	if d.ctx != nil {
		if err := d.ctx.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		d.ctx = nil
	}
	return firstErr
}

// Haxdfu uploads the haxdfu recovery-entry payload (304 B) and verifies
// the device enters haxed-DFU state. Idempotent.
func (d *Device) Haxdfu() error {
	if d == nil || d.dev == nil {
		return errors.New("device.Haxdfu: device closed")
	}
	return EnsureHaxedDFU(d.dev, false)
}

// SupportedFirmwares lists the iPod firmware versions wheelhouse has
// recipes and pins for. The first entry is the default IdentifyOF
// assumes until an on-device probe exists.
var SupportedFirmwares = []string{"2.0.4", "2.0.5", "2.0.1", "1.1.2"}

// ResolveFirmware validates a requested firmware version against
// SupportedFirmwares. An empty request yields the default. Unknown
// versions fail closed so a typo can never select unpinned inputs.
func ResolveFirmware(requested string) (string, error) {
	if requested == "" {
		return SupportedFirmwares[0], nil
	}
	for _, fw := range SupportedFirmwares {
		if fw == requested {
			return fw, nil
		}
	}
	if VideoSupport && requested == VideoFirmware {
		return "", fmt.Errorf("firmware %s is the iPod with video's (supported here: %v); on a "+
			"5.5G, install and restore take it explicitly, from the command line: "+
			"`wheelhouse install --fw %s` (custom firmware), `wheelhouse restore --fw %s` (Apple's)",
			requested, SupportedFirmwares, requested, requested)
	}
	return "", fmt.Errorf("unsupported firmware %q (supported: %v)", requested, SupportedFirmwares)
}

// IdentifyOF returns the firmware version to install. There is no
// on-device probe yet (it becomes necessary once a second firmware is
// supported), so this is ResolveFirmware of $WHEELHOUSE_FW — i.e. the
// default unless overridden, and always a supported version.
func (d *Device) IdentifyOF() (string, error) {
	fw, err := ResolveFirmware(os.Getenv("WHEELHOUSE_FW"))
	if err != nil {
		return "", fmt.Errorf("IdentifyOF: %w", err)
	}
	if d != nil {
		d.fw = fw
	}
	return fw, nil
}

// ErrOsosNotCached is returned by LoadCachedFirmware when no verified
// plaintext osos is in the cache yet (an install run has to decrypt it
// on-device first).
var ErrOsosNotCached = errors.New("decrypted osos not in cache (run `wheelhouse install` once to decrypt it on-device)")

// firmwareInputs is the host-side half of DownloadFirmware: pins, the
// verified stock MSE, and the plaintext-osos cache location.
type firmwareInputs struct {
	pins      *FirmwarePins
	mse       []byte
	ipswDir   string
	ososDir   string
	ososPath  string
	ososCache []byte // verified cached plaintext osos, nil on miss
}

// loadFirmwareInputs resolves pins (PinsFor: embedded, or
// $WHEELHOUSE_FIRMWARE_JSON),
// downloads/extracts and hash-gates the stock MSE, and checks the
// plaintext-osos cache. It touches no USB device.
//
// Cache layout ($WHEELHOUSE_IPSW_CACHE, default
// $XDG_CACHE_HOME/wheelhouse): ipsw/<pins.IPSWName> and
// osos/<fw>-<plaintext sha256>.bin. The osos cache is keyed by the
// pinned plaintext hash, so a stale file can never satisfy a new pin,
// and it is re-verified on every read.
func loadFirmwareInputs(of string) (*firmwareInputs, error) {
	pins, err := PinsFor(of)
	if err != nil {
		return nil, err
	}

	cache := os.Getenv("WHEELHOUSE_IPSW_CACHE")
	if cache == "" {
		cacheRoot, _ := platform.UserCacheDir()
		if cacheRoot == "" {
			cacheRoot = os.TempDir()
		}
		cache = filepath.Join(cacheRoot, "wheelhouse")
	}
	ipswDir := filepath.Join(cache, "ipsw")
	ososDir := filepath.Join(cache, "osos")
	for _, p := range []string{ipswDir, ososDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", p, err)
		}
	}
	ipsw := filepath.Join(ipswDir, pins.IPSWName)
	if err := DownloadIPSW(of, ipsw); err != nil {
		return nil, err
	}
	mse, err := ExtractMSEFromIPSW(ipsw, pins.MSEName)
	if err != nil {
		return nil, err
	}
	if err := VerifyBytes("stock MSE", mse, pins.MSEBytes, pins.MSESHA256); err != nil {
		return nil, err
	}

	in := &firmwareInputs{
		pins:     pins,
		mse:      mse,
		ipswDir:  ipswDir,
		ososDir:  ososDir,
		ososPath: filepath.Join(ososDir, of+"-"+pins.OsosSHA256+".bin"),
	}
	if cached, err := os.ReadFile(in.ososPath); err == nil {
		if img := cachedOsosImage(cached, mse, pins); img != nil {
			in.ososCache = img
			if len(img) != len(cached) {
				// An old body-only cache: store the image from now on.
				_ = writeFileAtomic(in.ososPath, img)
			}
			// A decrypt that was interrupted after this one finished
			// leaves a .part nothing would resume: drop it.
			_ = os.Remove(in.ososPath + ".part")
		}
		// Neither form matches the pin: treat as a miss.
	}
	return in, nil
}

// LoadCachedFirmware returns the stock MSE, plaintext osos and donor
// pieces for of without touching the device: the MSE comes from the
// (downloaded) IPSW, the osos and donors from the caches an earlier install
// filled. All are hash-gated. Returns ErrOsosNotCached / ErrDonorNotCached
// when a cache is empty.
func LoadCachedFirmware(of string, donors []DonorRange) (*FirmwareInputs, error) {
	in, err := loadFirmwareInputs(of)
	if err != nil {
		return nil, fmt.Errorf("device.LoadCachedFirmware: %w", err)
	}
	if in.ososCache == nil {
		return nil, ErrOsosNotCached
	}
	out := &FirmwareInputs{MSE: in.mse, Osos: in.ososCache, Donor: make([][]byte, len(donors))}
	for i, r := range donors {
		piece, ok := readDonorCache(in.ososDir, r)
		if !ok {
			return nil, fmt.Errorf("%w: %s +%#x", ErrDonorNotCached, r.Firmware, r.Offset)
		}
		out.Donor[i] = piece
	}
	return out, nil
}

// DonorRange is a piece of another firmware's plaintext osos.bin that a
// recipe copies (lba48: 2.0.4 code on a 1.1.2 or 2.0.1 iPod). The recipe pins its
// sha256; the bytes are decrypted on the user's own iPod.
type DonorRange struct {
	Firmware string
	Offset   int // in that firmware's plaintext osos.bin
	Size     int
	SHA256   string
}

// FirmwareInputs is what an install needs from Apple's firmware.
type FirmwareInputs struct {
	MSE, Osos []byte
	Donor     [][]byte // one per requested DonorRange, verified
	// Haxed: the iPod was put into haxed DFU to decrypt something; it must
	// re-enter standard DFU before install.dfu can run.
	Haxed bool
}

// ErrDonorNotCached is returned by LoadCachedFirmware when a donor piece
// has not been decrypted yet (an install has to do it on-device first).
var ErrDonorNotCached = errors.New("donor firmware piece not in cache (run `wheelhouse install` to decrypt it on-device)")

func donorCachePath(ososDir string, r DonorRange) string {
	sha := r.SHA256
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return filepath.Join(ososDir, fmt.Sprintf("%s-donor-%x-%x-%s.bin", r.Firmware, r.Offset, r.Size, sha))
}

func readDonorCache(ososDir string, r DonorRange) ([]byte, bool) {
	piece, err := os.ReadFile(donorCachePath(ososDir, r))
	if err != nil || VerifyBytes("cached donor", piece, int64(r.Size), r.SHA256) != nil {
		return nil, false
	}
	return piece, true
}

// DownloadFirmware fetches Apple's IPSW over HTTPS for of, unpacks the
// MSE, extracts the encrypted osos component (with its 0x1000 trailer),
// GKEY-decrypts it on the device's own AES engine via DecryptIMG1, and
// returns (stock MSE, plaintext osos). Both are hash-gated against the
// firmware.json pins loaded from bluewheel's firmware/<of>/firmware.json.
//
// `progress`, when non-nil, is called periodically (roughly once every
// 128 blocks, matching DecryptBytes) with a value in [0, 1] covering
// only the decrypt step — the IPSW download + MSE extract run in a
// fraction of the time and are not reported separately.
//
// Pins come from PinsFor (embedded from the bluewheel submodule, or
// $WHEELHOUSE_FIRMWARE_JSON); the cache root is $WHEELHOUSE_IPSW_CACHE
// (default: $XDG_CACHE_HOME/wheelhouse).
//
// donors are pieces of other firmwares the recipe needs (lba48); they are
// decrypted on the iPod in the same haxed-DFU session, verified against
// their pins and cached.
func (d *Device) DownloadFirmware(of string, donors []DonorRange, progress func(float64)) (*FirmwareInputs, error) {
	if d == nil || d.dev == nil {
		return nil, errors.New("device.DownloadFirmware: device closed")
	}
	in, err := loadFirmwareInputs(of)
	if err != nil {
		return nil, fmt.Errorf("device.DownloadFirmware: %w", err)
	}
	out := &FirmwareInputs{MSE: in.mse, Osos: in.ososCache, Donor: make([][]byte, len(donors))}
	var missing []int
	for i, r := range donors {
		if piece, ok := readDonorCache(in.ososDir, r); ok {
			out.Donor[i] = piece
		} else {
			missing = append(missing, i)
		}
	}

	// Everything cached: return BEFORE calling Haxdfu, so the device stays
	// in standard DFU -- critical because the next step (SendInstallDFU)
	// needs standard DFU to run install.dfu's IMG1 payload. Haxing the
	// device sends DNLOADed bytes to the CallPayload buffer instead of the
	// normal DFU loader, and install.dfu would never execute.
	if out.Osos != nil && len(missing) == 0 {
		if progress != nil {
			progress(1.0)
		}
		return out, nil
	}

	// Cache miss: enter haxed-DFU for the on-device decrypt. This leaves
	// the device in a state where install.dfu won't run until the user
	// re-enters standard DFU (Haxed).
	if err := EnsureHaxedDFU(d.dev, false); err != nil {
		return nil, fmt.Errorf("device.DownloadFirmware: haxdfu: %w", err)
	}
	out.Haxed = true
	if out.Osos == nil {
		if out.Osos, err = decryptOsos(d.dev, in, progress); err != nil {
			return nil, err
		}
	}
	if err := decryptDonors(d.dev, in, donors, missing, out.Donor); err != nil {
		return nil, err
	}
	return out, nil
}

// decryptDonors decrypts only the requested pieces of each donor
// firmware's osos (DecryptBlockRange), checks them against their pins and
// caches them.
func decryptDonors(ct ControlTransferer, in *firmwareInputs, donors []DonorRange, idx []int, out [][]byte) error {
	byFW := map[string][]int{}
	var order []string
	for _, i := range idx {
		fw := donors[i].Firmware
		if _, seen := byFW[fw]; !seen {
			order = append(order, fw)
		}
		byFW[fw] = append(byFW[fw], i)
	}
	for _, fw := range order {
		pins, err := PinsFor(fw)
		if err != nil {
			return fmt.Errorf("donor %s: %w", fw, err)
		}
		ipsw := filepath.Join(in.ipswDir, pins.IPSWName)
		if err := DownloadIPSW(fw, ipsw); err != nil {
			return fmt.Errorf("donor %s: %w", fw, err)
		}
		mse, err := ExtractMSEFromIPSW(ipsw, pins.MSEName)
		if err != nil {
			return fmt.Errorf("donor %s: %w", fw, err)
		}
		if err := VerifyBytes("donor MSE", mse, pins.MSEBytes, pins.MSESHA256); err != nil {
			return fmt.Errorf("donor %s: %w", fw, err)
		}
		enc, err := ExtractFromMSE(mse, "osos", true)
		if err != nil {
			return fmt.Errorf("donor %s: %w", fw, err)
		}
		if err := VerifyBytes("donor encrypted osos", enc, pins.OsosEncryptedBytes, pins.OsosEncryptedSHA); err != nil {
			return fmt.Errorf("donor %s: %w", fw, err)
		}
		_, body, err := ParseIMG1(enc)
		if err != nil {
			return fmt.Errorf("donor %s: %w", fw, err)
		}
		for _, i := range byFW[fw] {
			r := donors[i]
			at := r.Offset - IMG1HeaderSize // plaintext osos.bin = 0x800 header + body
			if at < 0 || r.Size <= 0 || at+r.Size > len(body) {
				return fmt.Errorf("donor %s +%#x (%d bytes) is outside the osos body", fw, r.Offset, r.Size)
			}
			first, end := at/0x30, (at+r.Size+0x2F)/0x30
			var buf bytesBuffer
			if err := DecryptBlockRange(ct, body, &buf, first, end, nil); err != nil {
				return fmt.Errorf("donor %s +%#x: %w", fw, r.Offset, err)
			}
			skip := at - first*0x30
			piece := append([]byte(nil), buf.b[skip:skip+r.Size]...)
			if err := VerifyBytes(fmt.Sprintf("donor %s +%#x", fw, r.Offset), piece, int64(r.Size), r.SHA256); err != nil {
				return fmt.Errorf("%w (this iPod did not decrypt the %s firmware as expected)", err, fw)
			}
			// Best effort: a failed cache write only costs a re-decrypt.
			_ = os.WriteFile(donorCachePath(in.ososDir, r), piece, 0o644)
			out[i] = piece
		}
	}
	return nil
}

// decryptOsos decrypts the stock osos on the device (resumable, cached).
func decryptOsos(ct ControlTransferer, in *firmwareInputs, progress func(float64)) ([]byte, error) {
	pins, mse, ososPath := in.pins, in.mse, in.ososPath
	enc, err := ExtractFromMSE(mse, "osos", true)
	if err != nil {
		return nil, err
	}
	if err := VerifyBytes("encrypted osos", enc, pins.OsosEncryptedBytes, pins.OsosEncryptedSHA); err != nil {
		return nil, err
	}

	hdr, body, err := ParseIMG1(enc)
	if err != nil {
		return nil, fmt.Errorf("device: decrypt osos: parse osos IMG1: %w", err)
	}

	// Resumable decrypt: the plaintext BODY streams into a .part file
	// as each 0x30-byte block comes back from the device. If the run
	// gets interrupted (Ctrl-C, cable unplugged, kernel panic), the
	// next call picks up where this one left off — round the partial
	// file down to a whole-block boundary, open for append, and point
	// DecryptBytesResume at the resumed block index.
	partPath := ososPath + ".part"
	startBlock := 0
	if info, err := os.Stat(partPath); err == nil {
		have := info.Size() / 0x30 * 0x30
		if have > 0 {
			if err := os.Truncate(partPath, have); err != nil {
				return nil, fmt.Errorf("device: decrypt osos: truncate .part: %w", err)
			}
		}
		startBlock = int(have / 0x30)
	}
	pf, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("device: decrypt osos: open .part: %w", err)
	}
	var decErr error
	// The fast way first (decrypt_cursor.go); where this iPod's boot ROM
	// isn't the one it was written for, or its read-back disagrees, the
	// older ways go on from where the file ends.
	cursorDone := false
	if cursorEnabled() {
		if err := installCursor(ct); err == nil {
			decErr = decryptCursor(ct, body, pf, startBlock*0x30, progress)
			if rerr := removeCursor(ct); rerr != nil && decErr == nil {
				decErr = fmt.Errorf("taking the read-back out: %w", rerr)
			}
			cursorDone = !errors.Is(decErr, ErrCursorUnsupported)
		}
		if !cursorDone {
			decErr = nil
			info, err := pf.Stat()
			if err != nil {
				return nil, err
			}
			startBlock = int(info.Size() / 0x30)
			if err := pf.Truncate(int64(startBlock) * 0x30); err != nil {
				return nil, fmt.Errorf("device: decrypt osos: truncate .part: %w", err)
			}
		}
	}
	if cursorDone {
		// decErr is the cursor decrypt's
	} else if bulkEnabled() {
		// Resume alignment for bulk: round partial size down to a whole
		// bulk group (BulkN chunks = BulkN × 0x30 bytes) so slot 0 of
		// each CallPayload still corresponds to a well-chained chunk boundary.
		// If startBlock is mid-group, we re-do the few chunks the file
		// doesn't carry — a <0.1% waste for 220k-chunk runs.
		bulkStart := (startBlock / BulkN) * BulkN
		if bulkStart < startBlock {
			if err := pf.Close(); err != nil {
				return nil, err
			}
			if err := os.Truncate(partPath, int64(bulkStart)*0x30); err != nil {
				return nil, fmt.Errorf("device: decrypt osos: realign .part: %w", err)
			}
			pf, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				return nil, fmt.Errorf("device: decrypt osos: reopen .part: %w", err)
			}
		}
		decErr = DecryptBytesResumeBulk(ct, body, pf, bulkStart, progress)
		if errors.Is(decErr, ErrBulkUnreadable) {
			// This iPod can't be read in bulk: go on one block at a time
			// from where the file ends (nothing of the failed group was
			// written).
			var at int64
			if info, err := pf.Stat(); err == nil {
				at = info.Size() / 0x30
			}
			_ = dfuSettle(ct) // out of the bulk reads' upload state
			decErr = DecryptBytesResume(ct, body, pf, int(at), progress)
		}
	} else {
		decErr = DecryptBytesResume(ct, body, pf, startBlock, progress)
	}
	if cerr := pf.Close(); cerr != nil && decErr == nil {
		decErr = cerr
	}
	if decErr != nil {
		// Leave .part in place so the next call resumes.
		return nil, fmt.Errorf("device: decrypt osos: decrypt: %w", decErr)
	}

	plainBody, err := os.ReadFile(partPath)
	if err != nil {
		return nil, err
	}
	osos := MakeUnsignedIMG1N3G(hdr.Entrypoint, plainBody)
	if err := VerifyBytes("decrypted osos", osos, pins.OsosBytes, pins.OsosSHA256); err != nil {
		// Hash miss: the .part is corrupt. Delete so the next run
		// starts fresh instead of looping on a broken cache.
		os.Remove(partPath)
		return nil, err
	}
	// Cache the whole image, header and body: what loadFirmwareInputs
	// checks against the pin. (The .part holds the body only; promoting it
	// as it was made every later run miss the cache and decrypt again.)
	// A failed write only costs a re-decrypt next time.
	if err := writeFileAtomic(ososPath, osos); err == nil {
		os.Remove(partPath)
	}
	return osos, nil
}

// writeFileAtomic writes data to path through a temporary file in the
// same directory and a rename, so a reader never sees half a file.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// cachedOsosImage turns a cached osos into the pinned image. A cache file
// written before the fix above holds the decrypted body only (no 0x800
// IMG1 header): the header is rebuilt from the MSE's encrypted osos, as
// decryptOsos does. Returns nil when neither form matches the pin.
func cachedOsosImage(cached, mse []byte, pins *FirmwarePins) []byte {
	if VerifyBytes("cached osos", cached, pins.OsosBytes, pins.OsosSHA256) == nil {
		return cached
	}
	enc, err := ExtractFromMSE(mse, "osos", true)
	if err != nil {
		return nil
	}
	hdr, _, err := ParseIMG1(enc)
	if err != nil {
		return nil
	}
	img := MakeUnsignedIMG1N3G(hdr.Entrypoint, cached)
	if VerifyBytes("cached osos body", img, pins.OsosBytes, pins.OsosSHA256) != nil {
		return nil
	}
	return img
}

// DiskModeSettleSeconds is how long OSOS needs on the USB bus before
// it takes 0xC6 updater commands — bluewheel's observation: commands
// sent earlier fail and appear to reset the iPod. 20 s was its first
// estimate; an iPod classic flashed fine after 5 (2026-11-09). Mirrors
// bluewheel/flash.py:SETTLE_SECONDS. diskModeSettle is what the waits use:
// $WHEELHOUSE_DISK_SETTLE (seconds) overrides it.
const DiskModeSettleSeconds = 5

func diskModeSettle() time.Duration {
	if v, err := strconv.Atoi(os.Getenv("WHEELHOUSE_DISK_SETTLE")); err == nil && v >= 0 && v <= 120 {
		return time.Duration(v) * time.Second
	}
	return DiskModeSettleSeconds * time.Second
}

// FlashBundle writes a firmware bundle over Apple's 0xC6 USBMS updater
// (UpdateStart → 32 KiB chunks → UpdateEnd), printing progress to
// stderr when `progress` is nil. The caller is expected to have set
// WaitDiskMode first. FlashBundle does NOT reboot the device — call
// Reboot to finalize and eject.
func (d *Device) FlashBundle(mse []byte, progress func(percent int)) error {
	if d == nil || d.disk == nil {
		return errors.New("device.FlashBundle: no iPod in disk mode open")
	}
	return FlashFirmware(d.disk, mse, progress)
}

// FirmwarePartitionFits: see the package function. Nothing is written.
func (d *Device) FirmwarePartitionFits(bundleLen int) (sizeKiB uint32, fits bool, err error) {
	if d == nil || d.disk == nil {
		return 0, false, fmt.Errorf("%w: no iPod in disk mode open", ErrFirmwarePartitionUnknown)
	}
	return FirmwarePartitionFits(d.disk, bundleLen)
}

// RecreateFirmwarePartition: see the package function. It erases the data
// partition.
func (d *Device) RecreateFirmwarePartition(bundleLen int) (after uint32, err error) {
	if d == nil || d.disk == nil {
		return 0, errors.New("device.RecreateFirmwarePartition: no iPod in disk mode open")
	}
	return RecreateFirmwarePartition(d.disk, bundleLen)
}

// SyncClock sets the iPod's clock to this computer's time (see the
// package function of that name).
func (d *Device) SyncClock() (before, after []byte, drift time.Duration, err error) {
	if d == nil || d.disk == nil {
		return nil, nil, 0, errors.New("device.SyncClock: no iPod in disk mode open")
	}
	return SyncClock(d.disk)
}

// Reboot finalizes the updater and ejects the medium, which makes the
// iPod restart into the newly flashed firmware. Must follow a
// successful FlashBundle on the same handle.
func (d *Device) Reboot() error {
	if d == nil || d.disk == nil {
		return errors.New("device.Reboot: no iPod in disk mode open")
	}
	return FinalizeReset(d.disk)
}
