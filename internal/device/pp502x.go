// SPDX-License-Identifier: GPL-3.0-or-later

// The iPod with video (5G/5.5G, PortalPlayer PP502x): its firmware
// partition, and restoring Apple's firmware 1.3 into it.
//
// Formats: Rockbox utils/ipodpatcher (read_partinfo, read_directory;
// GPL-2.0-or-later) and bluewheel's toolkit/pp502x.py + flash.py
// (video_plan; GPL-3.0-or-later, device-tested on a 5.5G).
//
// Nothing here talks to a device: the planner takes the partition's bytes
// and returns the bytes to write, so it is tested without hardware
// (pp502x_test.go). The block-device side is video_linux.go.

package device

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
)

// IPodVideoProductID is the USB product ID of an iPod with video (5G and
// 5.5G) in disk mode, its normal USB mode (linux-usb.org usb.ids: "iPod
// Video"; bluewheel's 5.5G enumerates as 05ac:1209).
const IPodVideoProductID uint16 = 0x1209

// VideoFirmware is the iPod with video firmware wheelhouse can restore.
const VideoFirmware = "1.3"

// ImagePin pins one image of a firmware partition.
type ImagePin struct {
	Bytes  int64
	SHA256 string
}

// VideoFirmwarePins pins Apple's firmware for one iPod with video family:
// the IPSW, the firmware-partition file inside it, and its images.
type VideoFirmwarePins struct {
	Firmware        string
	UpdaterFamilyID int
	IPSWName, URL   string
	IPSWBytes       int64
	IPSWSHA1        string // as lists of Apple's files give it (The Apple Wiki's)
	IPSWSHA256      string
	FirmwareName    string // the IPSW entry: a whole firmware-partition image
	FirmwareBytes   int64
	FirmwareSHA256  string
	SectorSize      int // the logical sector size the file is laid out for
	Osos, Rsrc      ImagePin
	Aupd            ImagePin // the flash-ROM updater image
}

// Video13 is Apple's firmware 1.3 for the 5.5G (UpdaterFamilyID 25).
//
// Verified 2026-11-07 by downloading URL: the IPSW's SHA1 is the one The
// Apple Wiki lists (Firmware/iPod, "Late 2006"); its manifest.plist names
// Firmware-25.6.3, UpdaterFamilyID 25, VisibleBuildID 19955712 (0x01308000).
// Firmware-25.6.3 parses as a format-3 firmware partition laid out for
// 2048-byte sectors, and its osos and rsrc images match bluewheel's
// firmware/1.3/firmware.json, which was dumped from a real 5.5G's firmware
// partition (osos 784ae3d5…, rsrc 080d43f7…). The aupd pin is from the same
// file (its directory checksum is not the byte sum, on the device too).
var Video13 = VideoFirmwarePins{
	Firmware:        "1.3",
	UpdaterFamilyID: 25,
	IPSWName:        "iPod_25.1.3.ipsw",
	URL: "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" +
		"061-2967.20080313.Cnvkg/iPod_25.1.3.ipsw",
	IPSWBytes:      6_533_633,
	IPSWSHA1:       "0f2dd984c5d56475bdf3c14b4bc7541b799f2c85",
	IPSWSHA256:     "840b2480ad5b692c098cb772c3d2bf8f58bf37557788782b596ac01c27ecdc32",
	FirmwareName:   "Firmware-25.6.3",
	FirmwareBytes:  13_905_920,
	FirmwareSHA256: "c32abc5ffcd68df22df5c90f13c1df272456baa703648e8ce48c9e856ae0eeb9",
	SectorSize:     0x800,
	Osos:           ImagePin{0x736000, "784ae3d5540fd2f89e8c947b93629e97f62a06dc311d9745aab143e4db6bb251"},
	Rsrc:           ImagePin{0x500800, "080d43f7cf87fb4b4a3f079ce7f35731a217031bf59f1fc80cb87fa49821af11"},
	Aupd:           ImagePin{0x106800, "86c24824839bc8a94dd53a14fca64894eac6d60059ada1db6c0235008dbb0a87"},
}

// Apple's firmware 1.3 for the iPods with video of UpdaterFamilyID 13 and
// 20, whose disks have 512-byte sectors. Downloaded 2026-12-29 from Apple's
// server (the URLs of Apple's own list for iTunes, iPodSoftwareVersions);
// each manifest.plist names its UpdaterFamilyID, FamilyID 6 and
// VisibleBuildID 19955712 (0x01308000), as the 5.5G's does. The two
// firmware files are byte for byte the same: a format-3 firmware partition
// laid out for 512-byte sectors (each image one sector past its
// devOffset), whose osos and rsrc are the 5.5G's without the zeros around
// them (bluewheel's firmware/1.3/firmware.json "same"); its aupd is its
// own.
func video13Pins(family int, folder string, ipswBytes int64, sha1, sha256 string) VideoFirmwarePins {
	return VideoFirmwarePins{
		Firmware:        "1.3",
		UpdaterFamilyID: family,
		IPSWName:        fmt.Sprintf("iPod_%d.1.3.ipsw", family),
		URL: "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" + folder +
			fmt.Sprintf("/iPod_%d.1.3.ipsw", family),
		IPSWBytes:      ipswBytes,
		IPSWSHA1:       sha1,
		IPSWSHA256:     sha256,
		FirmwareName:   fmt.Sprintf("Firmware-%d.6.3", family),
		FirmwareBytes:  13_895_680,
		FirmwareSHA256: "0bcb7219a9a7c05fa1e742ac070b9e2ad5c58745fdd9ed67e58182be07d0ca47",
		SectorSize:     0x200,
		Osos:           ImagePin{0x735a00, "f7b7670bafd1d6ac45effa00b4d314550c030218a953468cfc6057d6d80e6ea7"},
		Rsrc:           ImagePin{0x500000, "7693b7bbf0fb8095820de3adbfe8cd98fc835d2462a5115db93bae75871fe736"},
		Aupd:           ImagePin{0x106400, "0ad8225410acbb0a5522b00bc8f18c24a32d4864c8a4d1b8511547b9ac8a75c9"},
	}
}

// Video13Family13 and Video13Family20 are Apple's 1.3 for UpdaterFamilyID
// 13 and 20 (video13Pins).
var (
	Video13Family13 = video13Pins(13, "061-2965.20080313.R45jT", 6_526_351,
		"01862df4db3384247fce14aa1baa717225616c2a",
		"66aad071f960061dcfbdfe69773a698a59b9635c18ba9cb4478f57fd69306cb7")
	Video13Family20 = video13Pins(20, "061-2966.20080313.2WqrT", 6_526_335,
		"bf041893dbf1e0ad965bafb9a6eae0be276e164a",
		"351b19ec7f3eb6e4089a9598334a1f83aef097d88802826e51737f0420978142")
)

// VideoPins are Apple's 1.3 files wheelhouse knows, one per UpdaterFamilyID.
var VideoPins = []*VideoFirmwarePins{&Video13Family13, &Video13Family20, &Video13}

// VideoPinsFor returns the pins for an iPod with video family, or an error
// for a family wheelhouse has no Apple file of.
func VideoPinsFor(updaterFamilyID int) (*VideoFirmwarePins, error) {
	for _, pins := range VideoPins {
		if pins.UpdaterFamilyID == updaterFamilyID {
			p := *pins
			return &p, nil
		}
	}
	return nil, fmt.Errorf("no Apple firmware 1.3 for UpdaterFamilyID %d: wheelhouse has those "+
		"of UpdaterFamilyID 13, 20 and 25", updaterFamilyID)
}

// DownloadVideoIPSW fetches pins' IPSW into the cache file dest unless it
// is there, and checks it (VerifyVideoIPSW). A cache file that fails the
// check is removed, so the next run downloads it again.
func DownloadVideoIPSW(pins *VideoFirmwarePins, dest string) error {
	if info, err := os.Stat(dest); err != nil || info.Size() == 0 {
		if err := downloadFile(pins.URL, dest); err != nil {
			return err
		}
	}
	if err := VerifyVideoIPSW(pins, dest); err != nil {
		os.Remove(dest)
		return err
	}
	return nil
}

// VerifyVideoIPSW checks the IPSW at path against the pinned size and
// sha256.
func VerifyVideoIPSW(pins *VideoFirmwarePins, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return VerifyBytes(pins.IPSWName, data, pins.IPSWBytes, pins.IPSWSHA256)
}

// LoadVideoFirmware reads pins' firmware-partition file out of the IPSW at
// path and checks it against every pin: the file, and its osos, rsrc and
// aupd images.
func LoadVideoFirmware(pins *VideoFirmwarePins, ipswPath string) ([]byte, error) {
	data, err := ExtractMSEFromIPSW(ipswPath, pins.FirmwareName)
	if err != nil {
		return nil, err
	}
	if err := VerifyBytes(pins.FirmwareName, data, pins.FirmwareBytes, pins.FirmwareSHA256); err != nil {
		return nil, err
	}
	p, err := ParseVideoPartition(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pins.FirmwareName, err)
	}
	if err := p.verifyPins(pins); err != nil {
		return nil, fmt.Errorf("%s: %w", pins.FirmwareName, err)
	}
	return data, nil
}

// Firmware partition format (version 3, the iPod Video's).
const (
	videoDirectorySlots = 10
	videoEntrySize      = 40 // dev, name (reversed), id, devOffset, len, addr, entryOffset, chksum, vers, loadAddr
	videoVersVideo      = 0xb0
	// VideoSectorStep is the granularity of the writes: whole 2 KiB
	// sectors (bluewheel pp502x.IMAGE_STEP), the 5.5G's USB sector. What
	// they change is checked by the iPod's own sectors (videoSectors).
	VideoSectorStep = 0x800
	// VideoStoreOffset is where the plugins' store is in the firmware
	// partition (bluewheel toolkit/plugin.py STORE_OFFSET; the recipe's
	// plugins.store.offset), videoStoreBytes what the directory must be
	// past (STORE_BYTES).
	VideoStoreOffset = 0x2000
	videoStoreBytes  = 0x1000
)

// VideoImage is one entry of the firmware directory.
type VideoImage struct {
	Name                                                        string // "osos", "rsrc", "aupd", "hibe", ...
	Position                                                    int    // the entry's byte offset in the partition
	DevOffset, Len, Addr, EntryOffset, Checksum, Vers, LoadAddr uint32
}

// VideoPartition is a parsed firmware partition.
type VideoPartition struct {
	Data      []byte
	Directory int // byte offset of the first directory entry
	Images    []VideoImage
}

// ParseVideoPartition parses an iPod with video firmware partition (or
// Apple's firmware file, which has the same layout): the "]ih[" header,
// format version 3 and the directory, which must have an osos image built
// for the iPod Video (vers 0xb0xx). Checksums are not checked here.
func ParseVideoPartition(data []byte) (*VideoPartition, error) {
	if len(data) < 0x200 || string(data[0x100:0x104]) != "]ih[" {
		return nil, errors.New("not an iPod firmware partition (no ]ih[ header at 0x100)")
	}
	if v := binary.LittleEndian.Uint16(data[0x10a:]); v != 3 {
		return nil, fmt.Errorf("firmware partition format %d, not the iPod Video's 3", v)
	}
	p := &VideoPartition{Data: data, Directory: int(binary.LittleEndian.Uint32(data[0x104:])) + 0x200}
	for slot := 0; slot < videoDirectorySlots; slot++ {
		at := p.Directory + slot*videoEntrySize
		if at < 0 || at+videoEntrySize > len(data) {
			break
		}
		e := data[at : at+videoEntrySize]
		if dev := string(e[:4]); dev != "!ATA" && dev != "DNAN" {
			break
		}
		name := []byte{e[7], e[6], e[5], e[4]}
		w := func(i int) uint32 { return binary.LittleEndian.Uint32(e[8+4*i:]) }
		p.Images = append(p.Images, VideoImage{Name: string(name), Position: at,
			DevOffset: w(1), Len: w(2), Addr: w(3), EntryOffset: w(4), Checksum: w(5), Vers: w(6), LoadAddr: w(7)})
	}
	osos, ok := p.Image("osos")
	if !ok {
		return nil, errors.New("the firmware directory has no osos image")
	}
	if osos.Vers>>8 != videoVersVideo {
		return nil, fmt.Errorf("osos vers %#x: not an iPod Video firmware", osos.Vers)
	}
	return p, nil
}

// Image returns the directory entry named name.
func (p *VideoPartition) Image(name string) (VideoImage, bool) {
	for _, im := range p.Images {
		if im.Name == name {
			return im, true
		}
	}
	return VideoImage{}, false
}

// span is the partition range an image covers: its devOffset sector and its
// data, which starts one sector later (ipodpatcher fwoffset = start +
// sector_size).
func (im VideoImage) span(sectorSize int) (start, end int) {
	return int(im.DevOffset), int(im.DevOffset) + sectorSize + int(im.Len)
}

// ImageBytes returns image name's data for sectorSize-byte sectors.
func (p *VideoPartition) ImageBytes(name string, sectorSize int) ([]byte, error) {
	im, ok := p.Image(name)
	if !ok {
		return nil, fmt.Errorf("no %s image", name)
	}
	start := int(im.DevOffset) + sectorSize
	if end := start + int(im.Len); end <= len(p.Data) {
		return p.Data[start:end], nil
	}
	return nil, fmt.Errorf("%s image runs past the end of the partition", name)
}

// VideoChecksum is the directory checksum: the byte sum, modulo 2^32.
func VideoChecksum(b []byte) uint32 {
	var sum uint32
	for _, c := range b {
		sum += uint32(c)
	}
	return sum
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// verifyPins checks osos, rsrc and aupd against pins (laid out for
// pins.SectorSize), and the osos and rsrc checksums against the directory.
func (p *VideoPartition) verifyPins(pins *VideoFirmwarePins) error {
	for _, c := range []struct {
		name     string
		pin      ImagePin
		checksum bool
	}{{"osos", pins.Osos, true}, {"rsrc", pins.Rsrc, true}, {"aupd", pins.Aupd, false}} {
		data, err := p.ImageBytes(c.name, pins.SectorSize)
		if err != nil {
			return err
		}
		if err := VerifyBytes(c.name, data, c.pin.Bytes, c.pin.SHA256); err != nil {
			return err
		}
		if im, _ := p.Image(c.name); c.checksum && VideoChecksum(data) != im.Checksum {
			return fmt.Errorf("%s: the directory checksum %#x is not the image's byte sum %#x",
				c.name, im.Checksum, VideoChecksum(data))
		}
	}
	return nil
}

// VideoRestorePlan is what a restore writes.
type VideoRestorePlan struct {
	Partition []byte   // the whole firmware partition after the restore
	Sectors   []int    // offsets of the VideoSectorStep-byte sectors that change
	Notes     []string // what the restore replaces, for the user
}

// PlanVideoRestore plans putting Apple's firmware (apple: the pinned,
// verified firmware file from the IPSW) back into an iPod's firmware
// partition (current: all of it, as read from the iPod, whose disk has
// sectorSize-byte logical sectors).
//
// What it restores, as bluewheel's device-tested `flash.py --fw 1.3
// --restore` does from a backup: the osos and rsrc images (with the sector
// before each, and everything between them) and their two directory
// entries. Nothing else changes: the partition header, the other directory
// entries (hibe, which the iPod adds and may drop) and the aupd image stay
// as they are.
//
// It refuses, writing nothing, unless the partition already has the
// layout of Apple's 1.3 for this family:
//   - the iPod's sectors are the size the file is laid out for (2048 on
//     the 5.5G);
//   - same header, directory place, osos / rsrc slots and osos devOffset
//     (rsrc may be where a custom build moved it, past Apple's place: it
//     goes back to Apple's, and the moved copy stays, unused);
//   - its aupd image is 1.3's, byte for byte: Apple's 1.3 osos is only put
//     next to the flash-ROM updater it shipped with, and a restore never
//     triggers a flash-ROM update;
//   - no other image overlaps what is written.
//
// The result is checked again (every pin, and that only the directory
// sector and the osos / rsrc range change) before it is returned.
func PlanVideoRestore(current, apple []byte, sectorSize int, pins *VideoFirmwarePins) (*VideoRestorePlan, error) {
	return planVideoWrite(current, apple, apple, sectorSize, pins, func(c *VideoPartition) []string {
		var notes []string
		if old, err := c.ImageBytes("osos", sectorSize); err != nil || sha256Hex(old) != pins.Osos.SHA256 {
			notes = append(notes, "The iPod runs custom firmware: it is replaced with Apple's "+
				pins.Firmware+".")
		}
		if co, _ := c.Image("osos"); co.EntryOffset != 0 {
			notes = append(notes, "A third-party bootloader (such as Rockbox's) is on the iPod: "+
				"it is removed.")
		}
		if old, err := c.ImageBytes("rsrc", sectorSize); err != nil || sha256Hex(old) != pins.Rsrc.SHA256 {
			notes = append(notes, "The iPod's firmware resources aren't Apple's "+pins.Firmware+
				": they are replaced.")
		}
		if a, err := ParseVideoPartition(apple); err == nil {
			ar, _ := a.Image("rsrc")
			if cr, _ := c.Image("rsrc"); cr.DevOffset != ar.DevOffset {
				notes = append(notes, fmt.Sprintf("Custom firmware moved the resources to %#x: they "+
					"go back to Apple's place (the copy there is left unused).", cr.DevOffset))
			}
		}
		return notes
	}, func(after *VideoPartition) error { return after.verifyPins(pins) })
}

// checkVideoTarget is what every write to an iPod's firmware partition
// (current) checks first: the sector size apple (Apple's pinned firmware
// file) is laid out for, apple's pins, a partition at least as large in
// whole sectors, Apple's header and directory place, the osos and rsrc
// entries in Apple's slots with the osos at Apple's devOffset (rsrc may
// have been moved by custom firmware: the callers decide), and the iPod's
// aupd byte for byte apple's. Returns both parsed.
func checkVideoTarget(current, apple []byte, sectorSize int, pins *VideoFirmwarePins) (a, c *VideoPartition, err error) {
	if sectorSize != pins.SectorSize {
		return nil, nil, fmt.Errorf("this iPod's disk has %d-byte sectors; Apple's %s file for "+
			"UpdaterFamilyID %d is laid out for %d-byte sectors (the 5.5G's): refusing",
			sectorSize, pins.Firmware, pins.UpdaterFamilyID, pins.SectorSize)
	}
	if a, err = ParseVideoPartition(apple); err != nil {
		return nil, nil, fmt.Errorf("Apple's firmware: %w", err)
	}
	if err := a.verifyPins(pins); err != nil {
		return nil, nil, fmt.Errorf("Apple's firmware: %w", err)
	}
	if len(current) < len(apple) || len(current)%VideoSectorStep != 0 {
		return nil, nil, fmt.Errorf("the firmware partition is %#x bytes; Apple's firmware needs at "+
			"least %#x in whole %d-byte sectors", len(current), len(apple), VideoSectorStep)
	}
	if c, err = ParseVideoPartition(current); err != nil {
		return nil, nil, fmt.Errorf("the iPod's firmware partition: %w", err)
	}
	if !bytes.Equal(current[0x100:0x10c], apple[0x100:0x10c]) || c.Directory != a.Directory {
		return nil, nil, errors.New("the iPod's firmware partition header differs from Apple's " +
			"(another firmware version or layout): refusing")
	}
	ao, _ := a.Image("osos")
	ar, ok := a.Image("rsrc")
	if !ok {
		return nil, nil, errors.New("Apple's firmware has no rsrc image")
	}
	for _, want := range []VideoImage{ao, ar} {
		have, ok := c.Image(want.Name)
		if !ok {
			return nil, nil, fmt.Errorf("the iPod's firmware directory has no %s image: refusing", want.Name)
		}
		if have.Position != want.Position {
			return nil, nil, fmt.Errorf("the iPod's %s entry is in another directory slot than "+
				"Apple's: refusing", want.Name)
		}
	}
	if co, _ := c.Image("osos"); co.DevOffset != ao.DevOffset {
		return nil, nil, fmt.Errorf("the iPod's osos image is at %#x, Apple's at %#x: refusing",
			co.DevOffset, ao.DevOffset)
	}
	appleAupd, _ := a.ImageBytes("aupd", sectorSize)
	aupd, err := c.ImageBytes("aupd", sectorSize)
	if err != nil || !bytes.Equal(aupd, appleAupd) {
		return nil, nil, fmt.Errorf("the iPod's flash-ROM updater (aupd) is not %s's: this iPod is "+
			"not on firmware %s, which is all wheelhouse writes (use iTunes or Finder)",
			pins.Firmware, pins.Firmware)
	}
	return a, c, nil
}

// planVideoWrite is PlanVideoRestore's planner, writing source (Apple's
// firmware file) in place of the iPod's osos / rsrc range and their two
// directory entries. An rsrc that custom firmware moved (PlanVideoInstall)
// goes back to Apple's place with the rest; its copy at the moved place is
// left as it is, unused. notes describes what is replaced; check verifies
// the result.
func planVideoWrite(current, apple, source []byte, sectorSize int, pins *VideoFirmwarePins,
	notes func(*VideoPartition) []string, check func(*VideoPartition) error) (*VideoRestorePlan, error) {
	a, c, err := checkVideoTarget(current, apple, sectorSize, pins)
	if err != nil {
		return nil, err
	}
	if len(source) != len(apple) {
		return nil, fmt.Errorf("the firmware to write is %#x bytes, Apple's file %#x", len(source), len(apple))
	}
	src, err := ParseVideoPartition(source)
	if err != nil {
		return nil, fmt.Errorf("the firmware to write: %w", err)
	}
	ao, _ := a.Image("osos")
	ar, _ := a.Image("rsrc")
	for _, want := range []VideoImage{ao, ar} {
		if s, ok := src.Image(want.Name); !ok || s.Position != want.Position || s.DevOffset != want.DevOffset {
			return nil, fmt.Errorf("the firmware to write has its %s image elsewhere than Apple's", want.Name)
		}
	}
	if cr, _ := c.Image("rsrc"); cr.DevOffset < ar.DevOffset {
		return nil, fmt.Errorf("the iPod's rsrc image is at %#x, before Apple's place %#x: refusing",
			cr.DevOffset, ar.DevOffset)
	}
	appleAupd, _ := a.ImageBytes("aupd", sectorSize)

	// Write [osos devOffset, rsrc end): both images, the sector before
	// each, and nothing else of the images.
	wStart, _ := ao.span(sectorSize)
	_, wEnd := ar.span(sectorSize)
	if wStart%sectorSize != 0 || wEnd%sectorSize != 0 || wEnd > len(apple) {
		return nil, fmt.Errorf("Apple's osos/rsrc range %#x..%#x is not whole sectors", wStart, wEnd)
	}
	for _, name := range []string{"osos", "rsrc"} {
		im, _ := src.Image(name)
		if s, e := im.span(sectorSize); s < wStart || e > wEnd {
			return nil, fmt.Errorf("the firmware to write has its %s image (%#x..%#x) outside "+
				"Apple's osos/rsrc range %#x..%#x", name, s, e, wStart, wEnd)
		}
	}
	for _, im := range c.Images {
		if im.Name == "osos" || im.Name == "rsrc" {
			continue
		}
		s, e := im.span(sectorSize)
		if im.Len > 0 && s < wEnd && wStart < e {
			return nil, fmt.Errorf("the iPod's %s image (%#x..%#x) overlaps the osos/rsrc range: "+
				"refusing", im.Name, s, e)
		}
	}

	plan := &VideoRestorePlan{Partition: append([]byte(nil), current...), Notes: notes(c)}
	copy(plan.Partition[wStart:wEnd], source[wStart:wEnd])
	for _, im := range []VideoImage{ao, ar} {
		copy(plan.Partition[im.Position:im.Position+videoEntrySize], source[im.Position:im.Position+videoEntrySize])
	}

	// Check the result as the iPod's boot code will read it.
	after, err := ParseVideoPartition(plan.Partition)
	if err != nil {
		return nil, fmt.Errorf("the partition to write: %w", err)
	}
	if err := check(after); err != nil {
		return nil, fmt.Errorf("the partition to write: %w", err)
	}
	if a, err := after.ImageBytes("aupd", sectorSize); err != nil || !bytes.Equal(a, appleAupd) {
		return nil, errors.New("the partition to write: its flash-ROM updater (aupd) changed")
	}
	// The plugins' store: a custom build's record goes; another's bytes
	// stay as they are.
	store, err := setVideoStore(plan.Partition, a.Directory, nil)
	if err != nil {
		return nil, err
	}
	dirSector := a.Directory - a.Directory%sectorSize
	plan.Sectors, err = videoSectors(current, plan.Partition, sectorSize,
		[][2]int{{dirSector, dirSector + sectorSize}, {wStart, wEnd}, store},
		"the directory, the store and the osos/rsrc range")
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// videoSectors lists the VideoSectorStep-byte sectors after changes in
// current, the ones a plan writes. What changes is looked at by the
// iPod's sectorSize-byte sectors (a 5G's images begin at any 512-byte
// one: bluewheel flash.py video_plan), and refused outside allowed
// ([start, end) byte ranges, named by what).
func videoSectors(current, after []byte, sectorSize int, allowed [][2]int, what string) ([]int, error) {
	var out []int
	for off := 0; off < len(current); off += VideoSectorStep {
		end := min(off+VideoSectorStep, len(current))
		if bytes.Equal(current[off:end], after[off:end]) {
			continue
		}
		for at := off; at < end; at += sectorSize {
			e := min(at+sectorSize, end)
			if bytes.Equal(current[at:e], after[at:e]) {
				continue
			}
			if !slices.ContainsFunc(allowed, func(r [2]int) bool { return r[0] <= at && at < r[1] }) {
				return nil, fmt.Errorf("refusing: the write would change the sector at %#x, outside %s",
					at, what)
			}
		}
		out = append(out, off)
	}
	return out, nil
}

// setVideoStore is bluewheel flash.py video_store: the plugins' store in
// the partition being planned (part, its directory at directory), as every
// flash writes it anew: record for a plugins' base (padded with zeros),
// or none (nil) for a restore. A record of ours goes then; bytes there that
// are not a record of ours are left as they are by a restore and refuse a
// base's install. Returns the byte range it may change.
func setVideoStore(part []byte, directory int, record []byte) ([2]int, error) {
	start, end := VideoStoreOffset, VideoStoreOffset+VideoSectorStep
	if len(part) < end || len(record) > end-start {
		return [2]int{}, errors.New("the firmware partition has no room for the plugins' store")
	}
	block := part[start:end]
	skip := 0
	if bundle.IsStoreRecord(block) {
		skip = bundle.StoreRecordSize
	}
	if slices.ContainsFunc(block[skip:], func(b byte) bool { return b != 0 }) {
		if record == nil {
			return [2]int{start, start}, nil // not ours: left alone
		}
		return [2]int{}, fmt.Errorf("the firmware partition is not empty at %#x, where the "+
			"plugins' store goes: refusing", start)
	}
	if directory < VideoStoreOffset+videoStoreBytes {
		return [2]int{}, errors.New("the firmware partition's directory is where the plugins' store goes: refusing")
	}
	clear(block)
	copy(block, record)
	return [2]int{start, end}, nil
}

// VideoStoreRecord is the plugins' store as the firmware partition part
// holds it (VideoStoreOffset): its first bytes, for bundle.ParseStore; nil
// when the partition is too short.
func VideoStoreRecord(part []byte) []byte {
	if len(part) < VideoStoreOffset+bundle.StoreRecordSize {
		return nil
	}
	return part[VideoStoreOffset : VideoStoreOffset+bundle.StoreRecordSize]
}

// FirmwarePartitionLocation is where an iPod's firmware partition is on
// its disk.
type FirmwarePartitionLocation struct {
	Start, Size int64  // bytes from the start of the disk
	Scheme      string // "mbr" (a Windows-formatted iPod) or "apm" (Mac)
}

// FindFirmwarePartition reads an iPod disk's partition map with readAt
// (sectorSize: the disk's logical sector size) and returns its firmware
// partition as OSOS finds it (Disk_FindFirmwarePartition; bluewheel
// flash.py firmware_span): on a disk set up by Windows (FAT32) the DOS
// table's first entry of type 0 (or 0x3f) that is not empty, on one set up
// by a Mac (HFS+) the Apple Partition Map's Apple_MDFW, with an Apple_HFS
// partition beside it. Anything else is not an iPod's disk.
func FindFirmwarePartition(readAt func(off int64, n int) ([]byte, error), sectorSize int) (FirmwarePartitionLocation, error) {
	b0, err := readAt(0, 512)
	if err != nil {
		return FirmwarePartitionLocation{}, err
	}
	if len(b0) < 512 {
		return FirmwarePartitionLocation{}, errors.New("short read of the partition map")
	}
	switch {
	case b0[510] == 0x55 && b0[511] == 0xaa:
		entry := func(i int) (typ byte, start, size uint32) {
			e := b0[0x1be+16*i:]
			return e[4], binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		}
		for i := range 4 {
			if typ, start, size := entry(i); (typ == 0 || typ == 0x3f) && size != 0 && start != 0 {
				return FirmwarePartitionLocation{int64(start) * int64(sectorSize), int64(size) * int64(sectorSize), "mbr"}, nil
			}
		}
		return FirmwarePartitionLocation{}, errors.New("the partition table is not an iPod's " +
			"(no firmware partition: no entry of type 0)")
	case b0[0] == 'E' && b0[1] == 'R':
		block := int64(binary.BigEndian.Uint16(b0[2:]))
		if block < 512 || block%512 != 0 {
			return FirmwarePartitionLocation{}, fmt.Errorf("Apple Partition Map block size %d", block)
		}
		var fw *FirmwarePartitionLocation
		hfs := false
		count := int64(1)
		for i := int64(1); i <= count && i < 64; i++ {
			e, err := readAt(i*block, 512)
			if err != nil {
				return FirmwarePartitionLocation{}, err
			}
			if len(e) < 80 || e[0] != 'P' || e[1] != 'M' {
				break
			}
			count = int64(binary.BigEndian.Uint32(e[4:]))
			start := int64(binary.BigEndian.Uint32(e[8:])) * block
			size := int64(binary.BigEndian.Uint32(e[12:])) * block
			switch string(bytes.TrimRight(e[48:80], "\x00")) {
			case "Apple_MDFW":
				if fw == nil {
					fw = &FirmwarePartitionLocation{start, size, "apm"}
				}
			case "Apple_HFS":
				hfs = true
			}
		}
		if fw == nil || !hfs || fw.Start == 0 || fw.Size == 0 {
			return FirmwarePartitionLocation{}, errors.New("the Apple Partition Map is not an " +
				"iPod's (no Apple_MDFW firmware and Apple_HFS data partitions)")
		}
		return *fw, nil
	}
	return FirmwarePartitionLocation{}, errors.New("no partition table an iPod uses (DOS or Apple Partition Map)")
}
