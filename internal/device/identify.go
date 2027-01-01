// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
)

// DeviceInfo is what an iPod in disk mode reports about itself: fields of
// its SysInfoExtended plist, which it serves over SCSI INQUIRY vital
// product data pages 0xC2 onwards (bluewheel/flash.py device_information).
type DeviceInfo struct {
	SerialNumber    string
	BuildID         string // the running OSOS's internal build ("9.0.4")
	VisibleBuildID  string // the running firmware as Apple shows it ("2.0.4")
	FireWireGUID    string
	Language        string // e.g. "en-US"
	VolumeFormat    string // "HFSPLUS" (Mac) or "FAT32" (Windows)
	FamilyID        int    // -1 if absent
	UpdaterFamilyID int    // -1 if the plist has none
	RAMMB           int    // -1 if absent
	CorruptData     bool   // the iPod reports its data partition as corrupt
	DiskBytes       int64  // capacity, from the OS (0 if unknown)
	Model           string // from FamilyFirmware; "" if unknown
	Firmware        string // the firmware this hardware runs; "" if unknown
	// Custom firmware with bluewheel's sysinfo feature names itself in one
	// key, Bluewheel ("v0.2.0+318", "v0.1.2+318+dev-1b4e264";
	// bundle.ParseSysInfoKey): the build (its features,
	// "albumyear+bt+sysinfo", decoded from the bitmask;
	// bundle.Manifest.DecodeProfile; "unknown" when the key is malformed or
	// has no mask) and bluewheel's version, as recipe.json's
	// bluewheel_version ("v0.2.0", "v0.1.2+dev-1b4e264"; "" when
	// malformed). Empty on Apple's firmware and on builds without sysinfo.
	BluewheelProfile string
	BluewheelVersion string
	// A development build's commit, "1b4e264" ("1b4e264-dirty" built with
	// uncommitted changes); "" for a release.
	BluewheelCommit string
	// BluewheelPlugins: the iPod runs the plugins' base (its sysinfo plugin
	// reports BluewheelInstalled). BluewheelProfile is then the base
	// install's profile ("base+lba48+bt+clicker", bundle.Manifest.DecodeBase)
	// and BluewheelIdle the plugins on the iPod that this start did not load
	// ("" for none).
	BluewheelPlugins bool
	BluewheelIdle    string
	// BluewheelOff is BluewheelIdle's bits: the plugins on the iPod this
	// start did not load (switched off in Settings › Plugins, or left out
	// by the loader: BluewheelFailed says which).
	BluewheelOff uint64
	// BluewheelFailed is sysinfo's key of that name as the iPod sends it
	// (bundle.ParseFailures): the plugin that stopped its last start, or
	// that this one left out. "" when all is well.
	BluewheelFailed string
	// BootloaderDisk: the iPod is in its bootloader's own disk mode (the
	// buttons', or where a firmware that crashes as it starts leaves it),
	// where nothing of the firmware runs, custom or Apple's.
	BootloaderDisk bool
}

// BluewheelDevelopment reports whether the iPod runs a bluewheel
// development build (one that names itself).
func (i DeviceInfo) BluewheelDevelopment() bool { return i.BluewheelCommit != "" }

// DiskFormat names VolumeFormat for people.
func (i DeviceInfo) DiskFormat() string {
	switch i.VolumeFormat {
	case "HFSPLUS":
		return "Mac (HFS+)"
	case "FAT32":
		return "Windows (FAT32)"
	case "":
		return ""
	}
	return i.VolumeFormat
}

func (i DeviceInfo) String() string {
	model := i.Model
	if model == "" {
		model = "unknown model"
	}
	fw := i.Firmware
	if fw == "" {
		fw = "unknown firmware"
	}
	return fmt.Sprintf("%s (UpdaterFamilyID %d, runs %s; serial %s, build %s)",
		model, i.UpdaterFamilyID, fw, i.SerialNumber, i.BuildID)
}

// Platform is the iPod's hardware platform: it decides which of
// wheelhouse's code paths may talk to the iPod at all.
type Platform string

const (
	// PlatformClassic is the iPod classic (Samsung S5L8702): DFU, the
	// freeboot bootloader patch, bluewheel recipes, the 0xC6 updater.
	PlatformClassic Platform = "classic"
	// PlatformPP502x is the iPod with video, 5G and 5.5G (PortalPlayer
	// PP502x): no DFU, no 0xC6 updater; its firmware is a partition on
	// its disk. None of the Classic paths apply.
	PlatformPP502x Platform = "pp502x"
)

// Family is one UpdaterFamilyID: the hardware, the firmware it runs and
// its platform.
type Family struct {
	Model, Firmware string
	Platform        Platform
}

// Model2009With205 is the late-2009 iPod classic that shipped with 2.0.5.
const Model2009With205 = "iPod classic (late 2009, 2.0.5)"

// Late2009Firmware are Apple's firmwares for the late-2009 iPod classic that
// shipped before 2.0.5 (family 35), oldest first: one hardware, so the
// version it runs tells which it has (RunsFirmware), and Apple's bundle of
// any of them restores it (ResolveRestore).
var Late2009Firmware = []string{"2.0.2", "2.0.3", "2.0.4"}

// FamilyFirmware maps UpdaterFamilyID to the hardware and the firmware it
// ships with (bluewheel/flash.py FAMILY_FIRMWARE). A Classic cannot boot
// the other firmware, so this is the check that stops a bundle for the
// wrong firmware from reaching the updater.
//
// The iPod with video's IDs come from Apple's IPSW names and manifests
// (iPod_<UpdaterFamilyID>.<version>.ipsw; iPod_25.1.3.ipsw's manifest.plist
// says UpdaterFamilyID 25), not from a device's SysInfoExtended. They
// are listed so such an iPod is recognised and
// refused by every Classic path, never mistaken for an unknown model.
var FamilyFirmware = map[int]Family{
	// Model names carry no capacity: storage is often swapped (flash
	// adapters); DeviceInfo.DiskBytes says what is fitted.
	24: {"iPod classic (6th generation, 2007)", "1.1.2", PlatformClassic},
	// The 2008 120 GB model ships with 2.0.0/2.0.1 (Apple's catalogue:
	// iPod_33.2.0.1.ipsw).
	33: {"iPod classic (2008)", "2.0.1", PlatformClassic},
	// 2.0.4 unless it says it runs an older one (Late2009Firmware): Apple's
	// last for it, and what iTunes restores it with.
	35: {"iPod classic (late 2009)", "2.0.4", PlatformClassic},
	// The later late-2009 hardware that ships with 2.0.5 (bluewheel's
	// ClassicC): the family Apple's iPod_38.2.0.5.ipsw manifest names. It
	// may report 35 instead (below, Identify).
	38: {Model2009With205, "2.0.5", PlatformClassic},
	13: {"iPod with video (5th generation, 2005)", "1.3", PlatformPP502x},
	20: {"iPod with video (5th generation, 2005, revised)", "1.3", PlatformPP502x},
	25: {"iPod with video (5.5th generation, late 2006)", "1.3", PlatformPP502x},
}

// Platform is the iPod's platform as its UpdaterFamilyID says, or "" for
// an unknown family. Derived (not stored) so it survives DeviceInfo's
// JSON round trip through the privileged helper.
func (i DeviceInfo) Platform() Platform {
	return FamilyFirmware[i.UpdaterFamilyID].Platform
}

// ErrIPodVideo is wrapped by every refusal of a Classic code path on an
// iPod with video (5G/5.5G).
var ErrIPodVideo = errors.New("this is an iPod with video (5G/5.5G, PortalPlayer), not an iPod classic")

// VideoUnsupported explains, for an iPod with video, what wheelhouse can
// and cannot do with it.
func VideoUnsupported(model string) error {
	if model == "" {
		model = "iPod with video"
	}
	return fmt.Errorf("%w: the %s has no DFU mode and no bootloader patch, so the iPod "+
		"classic's install and update don't apply to it; firmware %s does: custom firmware "+
		"goes into its firmware partition (`sudo wheelhouse install --fw %s --dry-run` first) "+
		"and Apple's firmware 1.3 comes back with `sudo wheelhouse restore --fw %s --dry-run`",
		ErrIPodVideo, model, VideoFirmware, VideoFirmware, VideoFirmware)
}

// vpdPageBytes is the allocation length for one VPD page (flash.py: 0xfc).
const vpdPageBytes = 0xfc

// inquiryVPDCDB is the 6-byte INQUIRY for vital product data page `page`.
func inquiryVPDCDB(page uint8) []byte {
	return []byte{0x12, 1, page, vpdPageBytes >> 8, vpdPageBytes & 0xff, 0}
}

// vpdPayload checks an INQUIRY VPD response and returns its payload
// (after the 4-byte page header).
func vpdPayload(page uint8, data []byte) ([]byte, error) {
	if len(data) < 4 || data[0] != 0 || data[1] != page {
		return nil, fmt.Errorf("VPD page %#02x: invalid response", page)
	}
	n := int(data[2])<<8 | int(data[3])
	if 4+n > len(data) {
		n = len(data) - 4
	}
	return data[4 : 4+n], nil
}

// InquiryVPD reads one SCSI INQUIRY vital product data page and returns
// its payload (after the 4-byte page header).
func (m *MassStorage) InquiryVPD(page uint8) ([]byte, error) {
	data, err := m.Command(inquiryVPDCDB(page), nil, vpdPageBytes, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("VPD page %#02x: %w", page, err)
	}
	return vpdPayload(page, data)
}

// SysInfoPlist reads the SysInfoExtended plist the iPod splits across VPD
// pages 0xC2 onwards (0xC0 lists them; a short page ends the plist).
func (m *MassStorage) SysInfoPlist() ([]byte, error) { return SysInfo(m) }

// SysInfo reads the SysInfoExtended plist over any SCSI transport.
func SysInfo(s SCSI) ([]byte, error) {
	return readSysInfo(func(page uint8) ([]byte, error) {
		data, err := s.Command(inquiryVPDCDB(page), nil, vpdPageBytes, 10*time.Second)
		if err != nil {
			return nil, fmt.Errorf("VPD page %#02x: %w", page, err)
		}
		return vpdPayload(page, data)
	})
}

// readSysInfo collects the SysInfoExtended plist with any VPD reader (the
// libusb mass-storage transport, or the kernel's SCSI generic driver).
func readSysInfo(inquiry func(page uint8) ([]byte, error)) ([]byte, error) {
	if _, err := inquiry(0xc0); err != nil {
		return nil, err
	}
	var plist []byte
	for page := 0xc2; page <= 0xff; page++ {
		chunk, err := inquiry(uint8(page))
		if err != nil {
			return nil, err
		}
		plist = append(plist, chunk...)
		if len(chunk) != vpdPageBytes-4 {
			break
		}
	}
	return plist, nil
}

var (
	bluewheelKey = regexp.MustCompile(`<key>Bluewheel</key>`)
	installedKey = regexp.MustCompile(`^\d{1,10}$`)
	// What the running firmware's plist has and the bootloader's lacks (a
	// 1.1.2 iPod in each).
	runningKeys = regexp.MustCompile(`<key>(Language|BuiltInGames|rbsync)</key>`)
)

// ParseSysInfo pulls the fields wheelhouse needs out of a SysInfoExtended
// plist. Keys are matched directly rather than parsing the plist, as
// flash.py does: some iPods' plists carry duplicate keys.
func ParseSysInfo(plist []byte) DeviceInfo {
	field := func(key string) string {
		re := regexp.MustCompile(`<key>` + regexp.QuoteMeta(key) + `</key>\s*<[^>]*>([^<]+)<`)
		if m := re.FindSubmatch(plist); m != nil {
			return string(m[1])
		}
		return ""
	}
	number := func(key string) int {
		if v, err := strconv.Atoi(field(key)); err == nil {
			return v
		}
		return -1
	}
	info := DeviceInfo{
		SerialNumber:    field("SerialNumber"),
		BuildID:         field("BuildID"),
		VisibleBuildID:  field("VisibleBuildID"),
		FireWireGUID:    field("FireWireGUID"),
		Language:        field("Language"),
		VolumeFormat:    field("VolumeFormat"),
		FamilyID:        number("FamilyID"),
		UpdaterFamilyID: number("UpdaterFamilyID"),
		RAMMB:           number("RAM"),
		CorruptData: regexp.MustCompile(`<key>CorruptDataPartition</key>\s*<true/>`).
			Match(plist),
	}
	// bluewheel's sysinfo key: the version, the features as a bitmask
	// (bluewheel's features.json bits) decoded to the build's name, and a
	// development build's commit. A value that doesn't parse is still a
	// build that names itself: of features unknown here, never Apple's
	// firmware.
	if bluewheelKey.Match(plist) {
		info.BluewheelProfile = "unknown"
		if version, mask, hasMask, ok := bundle.ParseSysInfoKey(field("Bluewheel")); ok {
			info.BluewheelVersion = version
			info.BluewheelFailed = field("BluewheelFailed")
			info.BluewheelCommit, _ = bundle.DevCommit(version)
			if hasMask {
				info.BluewheelProfile = bundle.Features().DecodeProfile(mask)
			}
			// The sysinfo plugin's second key: the plugins with a file on
			// the iPod, a decimal bitmask (flash.py bluewheel_fields).
			if installed := field("BluewheelInstalled"); hasMask && installedKey.MatchString(installed) {
				if bits, err := strconv.ParseUint(installed, 10, 32); err == nil {
					info.BluewheelPlugins = true
					info.BluewheelProfile, info.BluewheelIdle = bundle.Features().DecodeBase(mask, bits)
					info.BluewheelOff = bits &^ mask
				}
			}
		}
	}
	if fam, ok := FamilyFirmware[info.UpdaterFamilyID]; ok {
		info.Model, info.Firmware = fam.Model, fam.Firmware
		info.BootloaderDisk = info.Platform() == PlatformClassic && info.BluewheelProfile == "" &&
			!runningKeys.Match(plist)
		info.RunsFirmware(info.VisibleBuildID)
	}
	return info
}

// RunsFirmware sets Model and Firmware of a family 35 iPod by the version it
// runs (fw): the late-2009 iPod classic has 2.0.2, 2.0.3 or 2.0.4. The later
// hardware that ships with 2.0.5 (bluewheel's ClassicC; its recovery mode is
// 05ac:1250) can report family 35 too, which 2.0.4 doesn't boot on: then
// only the firmware it reports tells them apart (Apple never offered 2.0.5
// to the 2.0.4 models). It reports whether fw is one of these; any other
// version, and any other family, changes nothing.
func (i *DeviceInfo) RunsFirmware(fw string) bool {
	switch {
	case i.UpdaterFamilyID != 35:
		return false
	case fw == "2.0.5":
		i.Model, i.Firmware = Model2009With205, fw
	case slices.Contains(Late2009Firmware, fw):
		i.Model, i.Firmware = FamilyFirmware[35].Model, fw
	default:
		return false
	}
	return true
}

// Identify reads the connected iPod's identity. It needs the disk-mode
// handle WaitDiskMode opens and sends only INQUIRY commands. The FireWire
// GUID it reports is checked against the bound iPod's serial (and binds it
// when unknown: Binding.CheckInfo): another iPod is an OtherIPodError.
func (d *Device) Identify() (DeviceInfo, error) {
	if d == nil || d.disk == nil {
		return DeviceInfo{}, errors.New("device.Identify: no iPod in disk mode open")
	}
	plist, err := SysInfo(d.disk)
	if err != nil {
		return DeviceInfo{}, fmt.Errorf("Identify: %w", err)
	}
	// A plist without UpdaterFamilyID reads as an unknown model, which
	// ResolveDetected only accepts with an explicit firmware.
	info := ParseSysInfo(plist)
	if err := d.binding().CheckInfo(info); err != nil {
		return info, err
	}
	return info, nil
}

// ResolveDetected picks the firmware to work with from what the user asked
// for (requested; may be empty) and what the iPod reports (info). An
// explicit request that contradicts the hardware is refused -- that image
// would not boot. With no request the detected firmware is used, and it
// must be one wheelhouse supports. An explicit request is honoured on an
// iPod whose family is unknown (the user's call, as in flash.py).
//
// An iPod with video (5G/5.5G) is always refused, whatever was requested:
// none of the Classic firmwares, nor their DFU and updater paths, apply to
// it (VideoUnsupported).
func ResolveDetected(requested string, info DeviceInfo) (string, error) {
	if info.Platform() == PlatformPP502x {
		return "", VideoUnsupported(info.Model)
	}
	if requested != "" {
		fw, err := ResolveFirmware(requested)
		if err != nil {
			return "", err
		}
		if info.Firmware != fw && slices.Contains(Late2009Firmware, info.Firmware) &&
			slices.Contains(Late2009Firmware, fw) {
			// Custom firmware leaves Apple's bootloader updater out, so it
			// goes on the version whose bootloader the iPod has.
			return "", fmt.Errorf("refusing --fw %s: this %s runs %s, and custom firmware is made for "+
				"the version the iPod runs; leave --fw out, or first put Apple's %s on it "+
				"(`wheelhouse restore --fw %s`)", fw, info.Model, info.Firmware, fw, fw)
		}
		if info.Firmware != "" && info.Firmware != fw {
			return "", fmt.Errorf("refusing --fw %s: this is an %s, which runs %s; a %s image "+
				"would not boot on it", fw, info.Model, info.Firmware, fw)
		}
		return fw, nil
	}
	if info.Firmware == "" {
		return "", fmt.Errorf("unknown iPod (UpdaterFamilyID %d); pass --fw to choose the "+
			"firmware explicitly", info.UpdaterFamilyID)
	}
	fw, err := ResolveFirmware(info.Firmware)
	if err != nil {
		return "", fmt.Errorf("this %s runs %s, which wheelhouse does not support yet: %w",
			info.Model, info.Firmware, err)
	}
	return fw, nil
}

// ResolveRestore is ResolveDetected for putting Apple's firmware back: its
// whole bundle, with the bootloader updater. Asked for explicitly, any of
// Late2009Firmware goes on an iPod that runs another of them; with no
// request the iPod keeps its version.
func ResolveRestore(requested string, info DeviceInfo) (string, error) {
	if slices.Contains(Late2009Firmware, requested) && slices.Contains(Late2009Firmware, info.Firmware) {
		return requested, nil
	}
	return ResolveDetected(requested, info)
}
