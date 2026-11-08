// SPDX-License-Identifier: GPL-3.0-only

// Custom firmware on the iPod with video 5.5G (firmware 1.3): the osos and
// rsrc images a recipe builds from Apple's (internal/bundle ApplyPP) go into
// a copy of Apple's firmware file, laid out as bluewheel's toolkit/pp502x.py
// replace_osos / replace_image do it, and that file is written over the
// iPod's osos / rsrc range exactly as the restore writes Apple's
// (planVideoWrite).

package device

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// Directory entry field offsets (pp502x.LENGTH, pp502x.CHECKSUM).
const (
	videoEntryLen      = 16
	videoEntryChecksum = 28
)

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

// CustomVideoFirmware returns Apple's firmware file (pinned) with osos and
// rsrc in place of its own: the osos where Apple's is, zero to the end of
// the longer of the two, and rsrc (as long as Apple's) over Apple's, each
// with its length and byte-sum checksum in the directory (bluewheel
// pp502x.Partition.replace_osos and replace_image). Nothing else moves: an
// osos longer than the room before rsrc is refused (bluewheel's make_room,
// which moves rsrc, is not ported).
func CustomVideoFirmware(apple []byte, pins *VideoFirmwarePins, osos, rsrc []byte) ([]byte, error) {
	a, err := ParseVideoPartition(apple)
	if err != nil {
		return nil, fmt.Errorf("Apple's firmware: %w", err)
	}
	if err := a.verifyPins(pins); err != nil {
		return nil, fmt.Errorf("Apple's firmware: %w", err)
	}
	base := pins.SectorSize
	out := bytes.Clone(apple)
	ao, _ := a.Image("osos")
	ar, _ := a.Image("rsrc")
	if len(osos) == 0 || len(osos)%VideoSectorStep != 0 {
		return nil, fmt.Errorf("the custom osos is %#x bytes, not whole %#x-byte sectors", len(osos), VideoSectorStep)
	}
	room := len(apple) - base - int(ao.DevOffset)
	for _, im := range a.Images {
		if im.DevOffset > ao.DevOffset && int(im.DevOffset-ao.DevOffset) < room {
			room = int(im.DevOffset - ao.DevOffset)
		}
	}
	if len(osos) > room {
		return nil, fmt.Errorf("the custom osos (%#x bytes) does not fit before the next image "+
			"(%#x bytes of room); moving rsrc is not supported", len(osos), room)
	}
	start := base + int(ao.DevOffset)
	end := start + max(len(osos), int(ao.Len))
	clear(out[start:end])
	copy(out[start:], osos)
	binary.LittleEndian.PutUint32(out[ao.Position+videoEntryLen:], uint32(len(osos)))
	binary.LittleEndian.PutUint32(out[ao.Position+videoEntryChecksum:], VideoChecksum(osos))

	if len(rsrc) != int(ar.Len) {
		return nil, fmt.Errorf("the custom rsrc is %#x bytes; Apple's is %#x", len(rsrc), ar.Len)
	}
	copy(out[base+int(ar.DevOffset):], rsrc)
	binary.LittleEndian.PutUint32(out[ar.Position+videoEntryChecksum:], VideoChecksum(rsrc))

	if err := checkVideoImages(out, pins, osos, rsrc); err != nil {
		return nil, fmt.Errorf("the custom firmware file: %w", err)
	}
	return out, nil
}

// checkVideoImages parses a firmware partition (or file) and checks its
// osos and rsrc are these, with checksums that verify.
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

// PlanVideoInstall plans writing custom firmware (custom:
// CustomVideoFirmware's file, built from apple, Apple's pinned firmware
// file) into an iPod's firmware partition (current: all of it, as read,
// on a disk of sectorSize-byte sectors). It writes and refuses exactly as
// PlanVideoRestore does: only [osos devOffset, rsrc end) and the osos and
// rsrc directory entries change; 2048-byte sectors, Apple's layout and
// slots, the iPod's aupd byte for byte 1.3's (so nothing pairs the build
// with another flash-ROM updater or starts a flash-ROM update), no other
// image in the range. The result is parsed again and must hold the custom
// osos and rsrc with checksums that verify, and Apple's aupd.
func PlanVideoInstall(current, apple, custom []byte, sectorSize int, pins *VideoFirmwarePins) (*VideoRestorePlan, error) {
	cp, err := ParseVideoPartition(custom)
	if err != nil {
		return nil, fmt.Errorf("the custom firmware file: %w", err)
	}
	osos, err := cp.ImageBytes("osos", pins.SectorSize)
	if err != nil {
		return nil, fmt.Errorf("the custom firmware file: %w", err)
	}
	rsrc, err := cp.ImageBytes("rsrc", pins.SectorSize)
	if err != nil {
		return nil, fmt.Errorf("the custom firmware file: %w", err)
	}
	if err := checkVideoImages(custom, pins, osos, rsrc); err != nil {
		return nil, fmt.Errorf("the custom firmware file: %w", err)
	}
	return planVideoWrite(current, apple, custom, sectorSize, pins, func(c *VideoPartition) []string {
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
		appleRsrc := sha256Hex(rsrc) == pins.Rsrc.SHA256
		switch {
		case err == nil && bytes.Equal(old, rsrc):
		case appleRsrc:
			notes = append(notes, "the rsrc image is not Apple's "+pins.Firmware+": Apple's is put back "+
				"(this build adds nothing to it)")
		default:
			notes = append(notes, "the rsrc image gets the build's additions (CFW_EXTRA.BIN)")
		}
		return notes
	}, func(after *VideoPartition) error {
		return checkVideoImages(after.Data, pins, osos, rsrc)
	})
}
