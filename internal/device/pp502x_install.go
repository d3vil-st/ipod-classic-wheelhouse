// SPDX-License-Identifier: GPL-3.0-or-later

// Custom firmware on the iPod with video 5.5G (firmware 1.3): the osos and
// rsrc images a recipe builds from Apple's (internal/bundle ApplyPP) are
// written into the iPod's firmware partition as bluewheel's device-tested
// flash.py video_plan does it (toolkit/pp502x.py make_room, replace_image,
// replace_osos): the osos where Apple's is, and rsrc where it is or, when
// the osos runs past where rsrc starts, moved to the first free place after
// every image and the hibernation area.

package device

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// Directory entry field offsets (pp502x.OFFSET, LENGTH, CHECKSUM).
const (
	videoEntryDevOffset = 12
	videoEntryLen       = 16
	videoEntryChecksum  = 28
)

// The hibernation area after the last image (pp502x.HIBERNATION_PAGE,
// HIBERNATION_DUMPS): a 0x1000-byte boot page, then a dump of the RAM plus
// a 0x800-byte header, used only while the directory has a hibe entry; the
// boot code may drop the entry, and the area must stay untouched even then
// (iPodFirm re/hibernation-restore.md). 64 MB of RAM, else 32 MB.
const videoHibernationPage = 0x1000

var videoHibernationDumps = []int{0x4000800, 0x2000800}

// VideoImages returns the osos and rsrc images of Apple's firmware file
// (LoadVideoFirmware's), checked against pins: what an iPod with video
// recipe is built from.
func VideoImages(apple []byte, pins *VideoFirmwarePins) (osos, rsrc []byte, err error) {
	a, err := ParseVideoPartition(apple)
	if err != nil {
		return nil, nil, fmt.Errorf("Apple's firmware: %w", err)
	}
	if err := a.verifyPins(pins); err != nil {
		return nil, nil, fmt.Errorf("Apple's firmware: %w", err)
	}
	osos, _ = a.ImageBytes("osos", pins.SectorSize)
	rsrc, _ = a.ImageBytes("rsrc", pins.SectorSize)
	return bytes.Clone(osos), bytes.Clone(rsrc), nil
}

// checkVideoImages parses a firmware partition and checks its osos and
// rsrc are these, with checksums that verify.
func checkVideoImages(data []byte, pins *VideoFirmwarePins, osos, rsrc []byte) error {
	p, err := ParseVideoPartition(data)
	if err != nil {
		return err
	}
	for _, c := range []struct {
		name string
		want []byte
	}{{"osos", osos}, {"rsrc", rsrc}} {
		got, err := p.ImageBytes(c.name, pins.SectorSize)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, c.want) {
			return fmt.Errorf("its %s image is not the custom one", c.name)
		}
		if im, _ := p.Image(c.name); VideoChecksum(got) != im.Checksum {
			return fmt.Errorf("%s: the directory checksum %#x is not the image's byte sum %#x",
				c.name, im.Checksum, VideoChecksum(got))
		}
	}
	if o, _ := p.Image("osos"); o.EntryOffset != 0 {
		return errors.New("its osos entry has an entry offset")
	}
	return nil
}

// videoRoom is pp502x.Partition.osos_room: the bytes osos may take, up to
// the next image (or the end of the partition), and that image's name.
func (p *VideoPartition) videoRoom(sectorSize int) (room int, next string) {
	o, _ := p.Image("osos")
	room = len(p.Data) - sectorSize - int(o.DevOffset)
	for _, im := range p.Images {
		if im.DevOffset > o.DevOffset && int(im.DevOffset-o.DevOffset) < room {
			room, next = int(im.DevOffset-o.DevOffset), im.Name
		}
	}
	return room, next
}

// videoMovedRsrc is where pp502x.Partition.make_room puts an rsrc of
// length bytes: the first free 2 KiB step after every image and, when the
// directory has no hibe entry, after the hibernation area (64 MB of RAM if
// there is room for it, else 32 MB). Returns the new devOffset.
func (p *VideoPartition) videoMovedRsrc(sectorSize, length int) (int, error) {
	last := 0
	for _, im := range p.Images {
		last = max(last, int(im.DevOffset)+int(im.Len))
	}
	if _, ok := p.Image("hibe"); !ok {
		space := len(p.Data) - sectorSize - last - videoHibernationPage
		dump := videoHibernationDumps[0]
		for _, d := range videoHibernationDumps {
			if d+length <= space {
				dump = d
				break
			}
		}
		last += videoHibernationPage + dump
	}
	at := (last + VideoSectorStep - 1) / VideoSectorStep * VideoSectorStep
	if sectorSize+at+length > len(p.Data) {
		return 0, fmt.Errorf("no room for rsrc (%#x bytes) after the last image and the "+
			"hibernation area: the firmware partition is %#x bytes", length, len(p.Data))
	}
	return at, nil
}

// PlanVideoInstall plans writing custom firmware (osos and rsrc: bundle
// ApplyPP's, built from apple, Apple's pinned firmware file) into an iPod's
// firmware partition (current: all of it, as read, on a disk of
// sectorSize-byte sectors), as bluewheel's flash.py video_plan does:
//   - rsrc stays where it is (Apple's place, or where earlier custom
//     firmware moved it) unless the osos runs past where it starts; then it
//     moves to the first free place after every image and the hibernation
//     area (make_room), and its old place becomes the osos's tail;
//   - the osos goes where Apple's is, zero to the end of the longer of the
//     old and new one; both directory entries are Apple's with the new
//     length, devOffset and byte-sum checksums.
//
// It refuses, writing nothing, what the restore refuses (sectors other than
// 2048 bytes, a header, directory or osos/rsrc slot other than Apple's, an
// aupd other than 1.3's) and anything that would change a sector outside
// the directory, the osos and rsrc's data, or overlap another image (aupd,
// hibe). The result is parsed again and must hold the custom osos and rsrc
// with checksums that verify, Apple's aupd, and the other directory
// entries as they were.
//
// rsrc (a build's: the 5.5G's layout, its volume at 0x600) is written as
// the iPod's directory entry has it (rsrcFor). store is the plugins'
// store's record to write (a plugins' base), or nil to leave none of ours
// (setVideoStore).
func PlanVideoInstall(current, apple, osos, rsrc, store []byte, sectorSize int, pins *VideoFirmwarePins) (*VideoRestorePlan, error) {
	a, c, err := checkVideoTarget(current, apple, sectorSize, pins)
	if err != nil {
		return nil, err
	}
	if len(osos) == 0 || len(osos)%sectorSize != 0 {
		return nil, fmt.Errorf("the custom osos is %#x bytes, not whole %#x-byte sectors", len(osos), sectorSize)
	}
	ao, _ := a.Image("osos")
	ar, _ := a.Image("rsrc")
	co, _ := c.Image("osos")
	cr, _ := c.Image("rsrc")
	if cr.EntryOffset != ar.EntryOffset || cr.Len != ar.Len {
		return nil, fmt.Errorf("the iPod's rsrc entry (%#x bytes from %#x) is not Apple's %s's for "+
			"UpdaterFamilyID %d: refusing", cr.Len, cr.EntryOffset, pins.Firmware, pins.UpdaterFamilyID)
	}
	if rsrc, err = rsrcFor(ar, rsrc); err != nil {
		return nil, err
	}
	if cr.DevOffset < ar.DevOffset {
		return nil, fmt.Errorf("the iPod's rsrc image is at %#x, before Apple's place %#x: refusing",
			cr.DevOffset, ar.DevOffset)
	}

	plan := &VideoRestorePlan{Partition: bytes.Clone(current), Notes: videoInstallNotes(c, osos, rsrc, sectorSize, pins)}
	rsrcAt := int(cr.DevOffset)
	if room, next := c.videoRoom(sectorSize); len(osos) > room {
		if next != "rsrc" {
			return nil, fmt.Errorf("the custom osos (%#x bytes) runs past the image after it, %s, "+
				"which only rsrc can be moved from", len(osos), next)
		}
		if rsrcAt, err = c.videoMovedRsrc(sectorSize, len(rsrc)); err != nil {
			return nil, err
		}
		plan.Notes = append(plan.Notes, fmt.Sprintf("the custom osos (%#x bytes) runs past where rsrc "+
			"starts: rsrc moves to %#x, after the last image and the hibernation area", len(osos), rsrcAt))
	} else if cr.DevOffset != ar.DevOffset {
		plan.Notes = append(plan.Notes, fmt.Sprintf("rsrc stays at %#x, where earlier custom firmware "+
			"moved it", cr.DevOffset))
	}
	// The osos must fit before the next image, rsrc in its new place
	// included (pp502x replace_osos, after make_room).
	room, next := len(current)-sectorSize-int(ao.DevOffset), ""
	for _, im := range c.Images {
		at := int(im.DevOffset)
		if im.Name == "rsrc" {
			at = rsrcAt
		}
		if at > int(ao.DevOffset) && at-int(ao.DevOffset) < room {
			room, next = at-int(ao.DevOffset), im.Name
		}
	}
	if len(osos) > room {
		return nil, fmt.Errorf("the custom osos (%#x bytes) does not fit before the next image, %s "+
			"(%#x bytes of room)", len(osos), next, room)
	}

	// The two entries: Apple's, with this build's devOffset, length and
	// checksums (an entry offset, e.g. Rockbox's, goes with the old osos).
	dir := plan.Partition
	copy(dir[ao.Position:ao.Position+videoEntrySize], apple[ao.Position:ao.Position+videoEntrySize])
	binary.LittleEndian.PutUint32(dir[ao.Position+videoEntryLen:], uint32(len(osos)))
	binary.LittleEndian.PutUint32(dir[ao.Position+videoEntryChecksum:], VideoChecksum(osos))
	copy(dir[ar.Position:ar.Position+videoEntrySize], apple[ar.Position:ar.Position+videoEntrySize])
	binary.LittleEndian.PutUint32(dir[ar.Position+videoEntryDevOffset:], uint32(rsrcAt))
	binary.LittleEndian.PutUint32(dir[ar.Position+videoEntryChecksum:], VideoChecksum(rsrc))

	// rsrc's data where it goes; the osos, zero to the end of the longer.
	rStart := sectorSize + rsrcAt
	copy(plan.Partition[rStart:], rsrc)
	oStart := sectorSize + int(ao.DevOffset)
	oEnd := oStart + max(len(osos), int(co.Len))
	clear(plan.Partition[oStart:oEnd])
	copy(plan.Partition[oStart:], osos)

	// rsrc must not touch another image (the osos is checked above).
	rEnd := rStart + len(rsrc)
	for _, im := range c.Images {
		if im.Name == "osos" || im.Name == "rsrc" || im.Len == 0 {
			continue
		}
		if s, e := im.span(sectorSize); s < rEnd && rStart < e {
			return nil, fmt.Errorf("rsrc at %#x..%#x would overlap the iPod's %s image (%#x..%#x): refusing",
				rStart, rEnd, im.Name, s, e)
		}
	}

	// Check the result as the iPod's boot code will read it.
	after, err := ParseVideoPartition(plan.Partition)
	if err != nil {
		return nil, fmt.Errorf("the partition to write: %w", err)
	}
	if err := checkVideoImages(plan.Partition, pins, osos, rsrc); err != nil {
		return nil, fmt.Errorf("the partition to write: %w", err)
	}
	appleAupd, _ := a.ImageBytes("aupd", sectorSize)
	if got, err := after.ImageBytes("aupd", sectorSize); err != nil || !bytes.Equal(got, appleAupd) {
		return nil, errors.New("the partition to write: its flash-ROM updater (aupd) changed")
	}
	for _, im := range c.Images {
		if im.Name != "osos" && im.Name != "rsrc" &&
			!bytes.Equal(plan.Partition[im.Position:im.Position+videoEntrySize], current[im.Position:im.Position+videoEntrySize]) {
			return nil, fmt.Errorf("the partition to write: its %s entry changed", im.Name)
		}
	}
	storeRange, err := setVideoStore(plan.Partition, c.Directory, store)
	if err != nil {
		return nil, err
	}
	dirSector := c.Directory - c.Directory%sectorSize
	plan.Sectors, err = videoSectors(current, plan.Partition, sectorSize,
		[][2]int{{dirSector, dirSector + sectorSize}, {oStart, oEnd}, {rStart, rEnd}, storeRange},
		"the directory, the store, the osos and rsrc")
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// videoRsrcVolume is where the volume begins in a build's rsrc image: its
// entry offset in the 5.5G's directory (bluewheel pp502x.RSRC_VOLUME).
const videoRsrcVolume = 0x600

// rsrcFor is bluewheel pp502x.rsrc_for: a build's rsrc image as the
// directory entry im has it, its volume at the entry offset there
// (FwPartition_FindImage), im.Len bytes.
func rsrcFor(im VideoImage, rsrc []byte) ([]byte, error) {
	if len(rsrc) < videoRsrcVolume || slices.ContainsFunc(rsrc[:videoRsrcVolume], func(b byte) bool { return b != 0 }) {
		return nil, errors.New("the custom rsrc is not laid out as a build's (its volume at 0x600)")
	}
	data := append(make([]byte, im.EntryOffset), rsrc[videoRsrcVolume:]...)
	if len(data) > int(im.Len) {
		if slices.ContainsFunc(data[im.Len:], func(b byte) bool { return b != 0 }) {
			return nil, fmt.Errorf("the custom rsrc does not fit the iPod's %#x bytes", im.Len)
		}
		data = data[:im.Len]
	}
	return append(data, make([]byte, int(im.Len)-len(data))...), nil
}

// videoInstallNotes says what an install replaces on the iPod (c).
func videoInstallNotes(c *VideoPartition, osos, rsrc []byte, sectorSize int, pins *VideoFirmwarePins) []string {
	var notes []string
	old, err := c.ImageBytes("osos", sectorSize)
	switch {
	case err == nil && bytes.Equal(old, osos):
		notes = append(notes, "the osos image is already this build's")
	case err == nil && sha256Hex(old) == pins.Osos.SHA256:
		notes = append(notes, "the osos image is Apple's "+pins.Firmware+": the custom build replaces it")
	default:
		notes = append(notes, "the osos image is neither Apple's "+pins.Firmware+" nor this build's "+
			"(other custom firmware): the custom build replaces it")
	}
	if co, _ := c.Image("osos"); co.EntryOffset != 0 {
		notes = append(notes, "a third-party bootloader (e.g. Rockbox's) is in the osos "+
			"image: it is removed with it")
	}
	old, err = c.ImageBytes("rsrc", sectorSize)
	switch {
	case err == nil && bytes.Equal(old, rsrc):
	case sha256Hex(rsrc) == pins.Rsrc.SHA256:
		notes = append(notes, "the rsrc image is not Apple's "+pins.Firmware+": Apple's is put back "+
			"(this build adds nothing to it)")
	default:
		notes = append(notes, "the rsrc image gets the build's additions (CFW_EXTRA.BIN)")
	}
	return notes
}
