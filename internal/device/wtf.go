// SPDX-License-Identifier: GPL-3.0-or-later

// Restore from DFU, as iTunes does: through Apple's "WTF" recovery loader.
//
// The sequence is wInd3x's `restore` (cmd/wInd3x/cmd_restore.go and
// pkg/cache, <https://github.com/freemyipod/wInd3x>; q3k, user890104,
// zizzy, d42; GPL-2.0-or-later), with the iPod classic's USB IDs and
// Apple's recovery bundles for it, as iTunes' version catalogue lists them
// (MobileDeviceSoftwareVersionsByVersion → RecoverySoftwareVersions: WTF
// keyed by the DFU product ID << 16, Firmware/DFU by the WTF product ID
// << 16). wInd3x itself only lists the nanos.
//
//  1. DFU (05ac:1223): the boot ROM is sent Apple's signed WTF image
//     (Firmware/dfu/WTF.x1223.RELEASE.dfu of x12230000_Recovery.ipsw) as a
//     plain DFU download, no exploit: it checks Apple's signature, decrypts
//     the image and runs it from RAM. The S5L8702's one WTF image serves the
//     iPod classic and the nano 3G alike.
//  2. WTF (05ac:1241 / 1245 / 1247 / 1250; 1242 on a nano 3G): the loader
//     names the hardware by its product ID. It is sent the recovery
//     firmware for that ID (Firmware/dfu/FIRMWARE.x12NN.RELEASE.dfu of
//     x12NN0000_Recovery.ipsw), over the same DFU protocol, in 0x400-byte
//     blocks as wInd3x sends it.
//  3. The recovery firmware runs from RAM and comes up in disk mode
//     (05ac:1261) with Apple's 0xC6 updater: the stock firmware (MSE) goes
//     in through it as in the restore from disk mode, and its eject
//     restarts the iPod.
//
// Neither image is written anywhere: an iPod that stops in WTF or in the
// recovery firmware is reset (Menu+Select) back into DFU. Nothing here
// formats the disk; the firmware partition is re-created (0xC6 0x94) only
// when it is too small for the MSE (RecreateFirmwarePartition, before the
// flash), as iTunes' restore does every time; the flow then formats the
// music partition after the restart (FormatData).
//
// The images are Apple's: wheelhouse carries only their sizes and hashes
// (RecoveryImage) and downloads them from Apple on the user's machine.

package device

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// The product IDs of Apple's WTF recovery loader on the S5L8702 (bluewheel
// flash.py DFU_PIDS; the recovery bundles' Restore.plist names the same
// IDs).
const (
	USBProductWTF6G    uint16 = 0x1241 // iPod classic (6th generation, 2007)
	USBProductWTF2008  uint16 = 0x1245 // iPod classic (2008, 120 GB)
	USBProductWTF2009  uint16 = 0x1247 // iPod classic (late 2009)
	USBProductWTF205   uint16 = 0x1250 // iPod classic that shipped with 2.0.5
	USBProductWTFNano3 uint16 = 0x1242 // iPod nano (3rd generation)

	// WTFPacketSize is the DNLOAD block size for the recovery firmware sent
	// to the WTF loader (wInd3x's dfu.SendImage chunk).
	WTFPacketSize = 0x400
)

// RecoveryImage pins one image of one of Apple's recovery bundles: the
// bundle (a zip, like an IPSW) and the image inside it.
type RecoveryImage struct {
	Bundle       string // file name, also the cache's
	URL          string
	BundleBytes  int64
	BundleSHA256 string
	Entry        string // the image's path in the bundle
	Bytes        int64
	SHA256       string
}

// WTFImage is Apple's WTF recovery loader for the S5L8702 (DFU 05ac:1223):
// IMG1 "8702" version 1.0, format 3 (signed, encrypted), 35,955 bytes.
// Bundle ProductBuildVersion 2.0.5.128.3.
var WTFImage = RecoveryImage{
	Bundle:       "x12230000_Recovery.ipsw",
	URL:          "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/041-8552.20121203.Bile3/x12230000_Recovery.ipsw",
	BundleBytes:  33799,
	BundleSHA256: "7af73591b613fbd704a20851214cb5f0811e5119c75d319d0f8d16eca3b48a40",
	Entry:        "Firmware/dfu/WTF.x1223.RELEASE.dfu",
	Bytes:        35955,
	SHA256:       "028df624c230ca36611c7cdb5c19d1e9f7c424a35e578acbbc6c76e8bafea2e6",
}

// The recovery firmware for each supported WTF product ID (IMG1 "8702" 1.0,
// format 3).
var (
	// 1.1.2.128.3, from the 1.1.2-era bundle 061-4728.20080707.
	RecoveryFirmware6G = RecoveryImage{
		Bundle:       "x12410000_Recovery.ipsw",
		URL:          "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/061-4728.20080707.Vlo09/x12410000_Recovery.ipsw",
		BundleBytes:  1155769,
		BundleSHA256: "44521a13fa818c042bb6912881b379139a0fbaffeff026982d7ae1a70f86c964",
		Entry:        "Firmware/dfu/FIRMWARE.x1241.RELEASE.dfu",
		Bytes:        1157731,
		SHA256:       "f94edf9254ba3a8abe8b6d0ef78fdc723fcedf45070863be1216f2b7c926e359",
	}
	// 2.0.0.128.2, from the 2.0.0-era bundle 061-4962.20080909: the one
	// Apple's catalogue names for this model.
	RecoveryFirmware2008 = RecoveryImage{
		Bundle:       "x12450000_Recovery.ipsw",
		URL:          "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/061-4962.20080909.Aaqs3/x12450000_Recovery.ipsw",
		BundleBytes:  1155741,
		BundleSHA256: "f5d6d1119ac94a0d264ced1f53ace6240ccca5aa04e4f3fbfc90ae1089b668db",
		Entry:        "Firmware/dfu/FIRMWARE.x1245.RELEASE.dfu",
		Bytes:        1157699,
		SHA256:       "519694e3fe31adcda499414c41eed6b687ac79f99c3a77f0e9b4c9770aa32bfa",
	}
	// 2.0.4.128.1, from the bundle iPod_35.2.0.4.ipsw ships in
	// (061-7299.20091217).
	RecoveryFirmware2009 = RecoveryImage{
		Bundle:       "x12470000_Recovery.ipsw",
		URL:          "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/061-7299.20091217.Bghyt/x12470000_Recovery.ipsw",
		BundleBytes:  1155750,
		BundleSHA256: "e93fb7de11418139a0cd86226325c1b03afc1766ad359d2db4d9f396a43fd836",
		Entry:        "Firmware/dfu/FIRMWARE.x1247.RELEASE.dfu",
		Bytes:        1157715,
		SHA256:       "03d532ad7cf6378702c5b3b5e44342b60776f4501c4b0b8223f19ee22ae8dddf",
	}
	// 2.0.5.128.3, from the bundle iPod_38.2.0.5.ipsw ships in
	// (041-8552.20121203).
	RecoveryFirmware205 = RecoveryImage{
		Bundle:       "x12500000_Recovery.ipsw",
		URL:          "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/041-8552.20121203.Bile3/x12500000_Recovery.ipsw",
		BundleBytes:  1155770,
		BundleSHA256: "b17986af9085a18f7ada3c453fe9ef6fb049b047ddff5796720f5ce87e19150b",
		Entry:        "Firmware/dfu/FIRMWARE.x1250.RELEASE.dfu",
		Bytes:        1157731,
		SHA256:       "0964cce8897e9631aa993e086295d657b1863038c45ccf55c87519af3b57cf5d",
	}
)

// WTFModel is what the WTF loader's product ID says about the iPod.
type WTFModel struct {
	Model           string
	UpdaterFamilyID int
	Firmware        string         // the firmware restored; "" = no restore from DFU
	Recovery        *RecoveryImage // nil = no restore from DFU
	// Unsupported says why there is no restore from DFU for it.
	Unsupported string
	// OtherFamilyIDs are the other UpdaterFamilyIDs the iPod may report in
	// disk mode.
	OtherFamilyIDs []int
}

// HasFamily reports whether id is a family the iPod may report.
func (m WTFModel) HasFamily(id int) bool {
	return id == m.UpdaterFamilyID || slices.Contains(m.OtherFamilyIDs, id)
}

// WTFModels maps the WTF loader's product ID to the iPod. The family and
// the firmware are FamilyFirmware's.
//
// 05ac:1245 (2008, 120 GB): its recovery firmware is 2.0.0's, and the iPod
// is restored with 2.0.1, as iTunes does.
//
// 05ac:1247 (late 2009): 2.0.2, 2.0.3 and 2.0.4 iPods alike, which can't be
// told apart there. It is restored with 2.0.4, as iTunes does, unless one of
// the others is asked for (ResolveRestore).
//
// 05ac:1250 shipped with 2.0.5 (x12500000_Recovery.ipsw); in disk mode it
// reports family 38, or 35 with firmware 2.0.5 (FamilyFirmware, Identify),
// so either matches it (Families).
var WTFModels = map[uint16]WTFModel{
	USBProductWTF6G:   {Model: FamilyFirmware[24].Model, UpdaterFamilyID: 24, Firmware: "1.1.2", Recovery: &RecoveryFirmware6G},
	USBProductWTF2009: {Model: FamilyFirmware[35].Model, UpdaterFamilyID: 35, Firmware: "2.0.4", Recovery: &RecoveryFirmware2009},
	USBProductWTF2008: {Model: FamilyFirmware[33].Model, UpdaterFamilyID: 33, Firmware: "2.0.1", Recovery: &RecoveryFirmware2008},
	USBProductWTF205: {Model: Model2009With205, UpdaterFamilyID: 38, Firmware: "2.0.5",
		Recovery: &RecoveryFirmware205, OtherFamilyIDs: []int{35}},
}

// ErrNano3G is the refusal when the WTF loader names an iPod nano 3G (it
// shares the Classic's DFU product ID).
var ErrNano3G = errors.New("the iPod in recovery mode is an iPod nano (3rd generation) " +
	"(05ac:1242), not an iPod classic: wheelhouse doesn't restore it")

// LoadRecoveryImage returns the pinned image img from its recovery bundle:
// bundle when given (a local copy), else the copy in dir, downloaded from
// Apple first if missing. The bundle and the image are checked against the
// pins; a cached bundle that fails them is removed so the next run fetches
// it again.
func LoadRecoveryImage(img RecoveryImage, dir, bundle string) ([]byte, error) {
	cached := bundle == ""
	if cached {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", dir, err)
		}
		bundle = filepath.Join(dir, img.Bundle)
		if info, err := os.Stat(bundle); err != nil || info.Size() == 0 {
			if err := downloadFile(img.URL, bundle); err != nil {
				return nil, err
			}
		}
	}
	raw, err := os.ReadFile(bundle)
	if err != nil {
		return nil, fmt.Errorf("recovery bundle: %w", err)
	}
	if err := VerifyBytes(img.Bundle, raw, img.BundleBytes, img.BundleSHA256); err != nil {
		if cached {
			_ = os.Remove(bundle)
		}
		return nil, err
	}
	data, err := ExtractMSEFromIPSW(bundle, img.Entry)
	if err != nil {
		return nil, err
	}
	if err := VerifyBytes(img.Entry, data, img.Bytes, img.SHA256); err != nil {
		return nil, err
	}
	if len(data) < 4 || string(data[:4]) != IMG1Magic {
		return nil, fmt.Errorf("%s: not an IMG1 %q image", img.Entry, IMG1Magic)
	}
	return data, nil
}

// SendRecoveryLoader sends Apple's WTF image (LoadRecoveryImage(WTFImage))
// to the iPod in standard DFU: a plain DFU download, which the boot ROM
// checks against Apple's signature and runs from RAM. The iPod then leaves
// DFU and comes back as the WTF loader (WaitWTF).
func (d *Device) SendRecoveryLoader(wtf []byte) error {
	if d == nil || d.dev == nil {
		return errors.New("device.SendRecoveryLoader: no iPod in DFU open")
	}
	if err := SendDFUImage(d.dev, wtf); err != nil {
		return fmt.Errorf("sending the recovery loader: %w", err)
	}
	return nil
}

// recoveryAttempts is how often the recovery firmware is sent to the WTF
// loader before giving up (wInd3x tries 10 times; the loader sometimes
// refuses the first transfer just after it enumerates).
var recoveryAttempts = 3

// recoveryRetryWait is the pause before another attempt.
var recoveryRetryWait = time.Second

// SendRecoveryFirmware sends the recovery firmware for this iPod's WTF
// product ID to the WTF loader (WaitWTF's handle), in WTFPacketSize blocks,
// trying again (after a DFU ABORT, which takes a half-done download back to
// dfuIDLE) when a transfer fails. The iPod then starts it from RAM and
// comes up in disk mode (WaitDiskMode).
func (d *Device) SendRecoveryFirmware(fw []byte) error {
	if d == nil || d.dev == nil {
		return errors.New("device.SendRecoveryFirmware: no iPod in WTF mode open")
	}
	return sendRecoveryFirmware(d.dev, fw)
}

func sendRecoveryFirmware(ct ControlTransferer, fw []byte) error {
	var err error
	for attempt := 1; attempt <= recoveryAttempts; attempt++ {
		if attempt > 1 {
			_, _ = ct.Control(bmRequestClassOut, DFUAbort, 0, 0, nil, DefaultTimeout)
			if serr := sleep(recoveryRetryWait); serr != nil {
				return serr
			}
		}
		if err = SendDFUImageBlocks(ct, fw, WTFPacketSize); err == nil {
			return nil
		}
		dfudebug("recovery firmware, attempt %d: %v", attempt, err)
	}
	return fmt.Errorf("sending the recovery firmware (%d attempts): %w", recoveryAttempts, err)
}

// WTFSettle is the pause between the WTF loader enumerating and the first
// transfer to it (wInd3x waits a second).
var WTFSettle = time.Second

// WaitWTF waits (up to timeout) for the bound iPod (b) to come up in
// Apple's WTF recovery loader, after SendRecoveryLoader: on the USB port it
// was on in DFU (checked as WaitDFU checks it), as one of the loader's
// product IDs. It opens the loader, claims interface 0 and returns it with
// the product ID, which says the model (WTFModels). A nano 3G's loader is
// ErrNano3G. Where the system can't list iPods, the first WTF device opens.
func WaitWTF(timeout time.Duration, b *Binding) (*Device, uint16, error) {
	if b == nil {
		b = &Binding{}
	}
	ctx, err := NewUSBContext()
	if err != nil {
		return nil, 0, err
	}
	deadline := time.Now().Add(timeout)
	fail := func(err error) (*Device, uint16, error) {
		ctx.Close()
		if list, ok := attachedIPods(); ok && len(list) == 1 && list[0].Kind == KindNano3G {
			return nil, 0, ErrNano3G
		}
		return nil, 0, err
	}
	var openErr error // the last failure to open it: it is there, but can't be reached
	var failingSince time.Time
	late := func() error {
		if openErr != nil {
			return fmt.Errorf("WaitWTF: the iPod is in Apple's recovery loader, but it can't be "+
				"opened (%v): on Linux, `wheelhouse setup-usb` again (the rule covers the "+
				"recovery mode since this version) or run as root; on Windows, close iTunes and "+
				"try again (Apple's driver, from iTunes, or WinUSB)", openErr)
		}
		return fmt.Errorf("WaitWTF: the iPod didn't come up in Apple's recovery loader "+
			"(05ac:%04x, %04x, %04x or %04x) within %s", USBProductWTF6G, USBProductWTF2008,
			USBProductWTF2009, USBProductWTF205, timeout)
	}
	for {
		p, known, err := waitIPod(b, KindClassic, ModeWTF, deadline)
		if errors.Is(err, ErrNotAttached) {
			return fail(late())
		}
		if err != nil {
			return fail(err)
		}
		pids := []uint16{p.PID}
		if !known || p.PID == 0 {
			pids = []uint16{USBProductWTF6G, USBProductWTF2008, USBProductWTF2009, USBProductWTF205}
		}
		if err := ctx.Rescan(); err != nil { // the bus as it is now (see Rescan)
			return fail(err)
		}
		for _, pid := range pids {
			dev, err := ctx.OpenAt(USBVendorID, pid, p.Port) // p.Port "" (unknown): the first
			if err != nil && known {
				dev, err = openNative(pid, err)
			}
			if err != nil {
				if known {
					if openErr == nil {
						failingSince = time.Now()
					}
					openErr = err
					if time.Since(failingSince) > openGrace { // waiting won't help (OpenError)
						return fail(&OpenError{Mode: ModeWTF, PID: pid, Err: err})
					}
				}
				continue
			}
			if cerr := dev.Claim(0); cerr != nil {
				dev.Close()
				ctx.Close()
				return nil, 0, fmt.Errorf("WaitWTF: claim: %w", cerr)
			}
			if known {
				b.Bind(p)
			}
			if err := sleep(WTFSettle); err != nil {
				dev.Close()
				ctx.Close()
				return nil, 0, err
			}
			return &Device{ctx: ctx, dev: dev, Bound: b}, pid, nil
		}
		if time.Now().After(deadline) {
			return fail(late())
		}
		if err := sleep(250 * time.Millisecond); err != nil {
			ctx.Close()
			return nil, 0, err
		}
	}
}
