// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
)

// The iPod's disk as the host sees it in disk mode, over the SCSI
// connection the flash uses: on an iPod classic that is the music
// partition's area only, from the end of the firmware partition (which the
// iPod keeps in a map of its own). READ CAPACITY, READ and WRITE (10).

// dataIOTimeout is for one read or write; a write of zeros that the iPod
// flushes to a slow card can take a while.
const dataIOTimeout = 60 * time.Second

// scsiDisk is diskfmt's Disk over SCSI.
type scsiDisk struct {
	s  SCSI
	bs int
}

// DataGeometry is the disk's size as the iPod reports it (READ CAPACITY).
func DataGeometry(s SCSI) (diskfmt.Geometry, error) {
	in, err := s.Command([]byte{0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0}, nil, 8, flashDefaultTO)
	if err != nil {
		return diskfmt.Geometry{}, fmt.Errorf("READ CAPACITY: %w", err)
	}
	if len(in) != 8 {
		return diskfmt.Geometry{}, fmt.Errorf("READ CAPACITY: %d bytes, want 8", len(in))
	}
	last, bs := binary.BigEndian.Uint32(in[0:]), binary.BigEndian.Uint32(in[4:])
	if last == 0xFFFFFFFF {
		return diskfmt.Geometry{}, errors.New("READ CAPACITY: the disk has more blocks than 32 bits count")
	}
	if last == 0 || bs < 512 || bs > 4096 || bs&(bs-1) != 0 {
		return diskfmt.Geometry{}, fmt.Errorf("READ CAPACITY: %d blocks of %d bytes", uint64(last)+1, bs)
	}
	return diskfmt.Geometry{Blocks: uint64(last) + 1, BlockSize: int(bs)}, nil
}

func rw10(op byte, lba uint64, blocks int) []byte {
	cdb := make([]byte, 10)
	cdb[0] = op
	binary.BigEndian.PutUint32(cdb[2:], uint32(lba))
	binary.BigEndian.PutUint16(cdb[7:], uint16(blocks))
	return cdb
}

func (d scsiDisk) ReadBlocks(lba uint64, n int) ([]byte, error) {
	if n <= 0 || n > 0xFFFF || lba+uint64(n) > 1<<32 {
		return nil, fmt.Errorf("READ: %d blocks at %d", n, lba)
	}
	in, err := d.s.Command(rw10(0x28, lba, n), nil, n*d.bs, dataIOTimeout)
	if err != nil {
		return nil, fmt.Errorf("READ %d blocks at %d: %w", n, lba, err)
	}
	if len(in) != n*d.bs {
		return nil, fmt.Errorf("READ %d blocks at %d: %d bytes", n, lba, len(in))
	}
	return in, nil
}

func (d scsiDisk) WriteBlocks(lba uint64, data []byte) error {
	n := len(data) / d.bs
	if n <= 0 || n > 0xFFFF || len(data)%d.bs != 0 || lba+uint64(n) > 1<<32 {
		return fmt.Errorf("WRITE: %d bytes at block %d", len(data), lba)
	}
	if _, err := d.s.Command(rw10(0x2A, lba, n), data, 0, dataIOTimeout); err != nil {
		return fmt.Errorf("WRITE %d blocks at %d: %w", n, lba, err)
	}
	return nil
}

// ProbeData looks for a partition table or a filesystem at the start of
// the disk the host sees (diskfmt.Probe). It only reads.
func ProbeData(s SCSI) (diskfmt.Content, error) {
	g, err := DataGeometry(s)
	if err != nil {
		return diskfmt.Content{}, err
	}
	return diskfmt.Probe(scsiDisk{s, g.BlockSize}, g)
}

// ErrRawDataView: the iPod shows the host its whole disk, firmware
// partition included, instead of the music partition's area.
var ErrRawDataView = errors.New("the iPod shows its whole disk, not the music partition's area")

// firmwareBlock is where the updater writes a bundle's first block, in
// blocks of the whole disk (Scsi_UpdateChunk's base sector).
const firmwareBlock = 63

// CheckDataView makes sure the disk the host sees is the music partition's
// area before it is written to. Right after a flash's restart an iPod was
// seen showing its whole disk from raw block 0 (bluewheel, 2026-11-09:
// 49,217 blocks more, reads of block 0 failing, right again after a
// replug); formatting that would overwrite the iPod's own partition map
// and the firmware. So: blocks 0 and 63 must read, and block 63 must not
// be the first block of the firmware just flashed (ErrRawDataView).
func CheckDataView(s SCSI, firmware []byte) error {
	g, err := DataGeometry(s)
	if err != nil {
		return err
	}
	d := scsiDisk{s, g.BlockSize}
	if _, err := d.ReadBlocks(0, 1); err != nil {
		return err
	}
	at, err := d.ReadBlocks(firmwareBlock, 1)
	if err != nil {
		return err
	}
	if len(firmware) >= g.BlockSize && bytes.Equal(at, firmware[:g.BlockSize]) {
		return ErrRawDataView
	}
	return nil
}

// FormatData writes an empty music volume over the disk the host sees
// (diskfmt.Format) and has the iPod flush it (SYNCHRONIZE CACHE). It
// returns the disk's size.
func FormatData(s SCSI, fs diskfmt.FS, progress func(float64)) (diskfmt.Geometry, error) {
	g, err := DataGeometry(s)
	if err != nil {
		return g, err
	}
	if err := diskfmt.Format(scsiDisk{s, g.BlockSize}, g, fs, diskfmt.Options{Progress: progress}); err != nil {
		return g, err
	}
	if _, err := s.Command([]byte{0x35, 0, 0, 0, 0, 0, 0, 0, 0, 0}, nil, 0, 60*time.Second); err != nil {
		return g, fmt.Errorf("SYNCHRONIZE CACHE: %w", err)
	}
	time.Sleep(syncSettle)
	return g, nil
}

// Eject ends disk mode: allow medium removal, then eject. The iPod goes on
// with its firmware and mounts the volume itself.
func Eject(s SCSI) error {
	if _, err := s.Command([]byte{0x1E, 0, 0, 0, 0, 0}, nil, 0, flashDefaultTO); err != nil {
		return fmt.Errorf("allow medium removal: %w", err)
	}
	if _, err := s.Command([]byte{0x1B, 0, 0, 0, 2, 0}, nil, 0, flashDefaultTO); err != nil {
		return fmt.Errorf("eject: %w", err)
	}
	return nil
}

// ProbeData: see the package function.
func (d *Device) ProbeData() (diskfmt.Content, error) {
	if d == nil || d.disk == nil {
		return diskfmt.Content{}, errors.New("device.ProbeData: no iPod in disk mode open")
	}
	return ProbeData(d.disk)
}

// FormatData: see the package function.
func (d *Device) FormatData(fs diskfmt.FS, progress func(float64)) (diskfmt.Geometry, error) {
	if d == nil || d.disk == nil {
		return diskfmt.Geometry{}, errors.New("device.FormatData: no iPod in disk mode open")
	}
	return FormatData(d.disk, fs, progress)
}

// Eject: see the package function.
func (d *Device) Eject() error {
	if d == nil || d.disk == nil {
		return errors.New("device.Eject: no iPod in disk mode open")
	}
	return Eject(d.disk)
}

// CheckDataView: see the package function.
func (d *Device) CheckDataView(firmware []byte) error {
	if d == nil || d.disk == nil {
		return errors.New("device.CheckDataView: no iPod in disk mode open")
	}
	return CheckDataView(d.disk, firmware)
}

// MeasureData reads the size of the disk the host sees and how much of it
// the music volume on it uses (diskfmt.Measure). It only reads.
func MeasureData(s SCSI) (diskfmt.Geometry, diskfmt.Extent, error) {
	g, err := DataGeometry(s)
	if err != nil {
		return g, diskfmt.Extent{}, err
	}
	e, err := diskfmt.Measure(scsiDisk{s, g.BlockSize}, g)
	return g, e, err
}

// FitDataPartition shortens a DOS partition entry that runs past the disk's
// end, the volume in it untouched (diskfmt.FitPartition), and has the iPod
// flush it.
func FitDataPartition(s SCSI) error {
	g, err := DataGeometry(s)
	if err != nil {
		return err
	}
	if err := diskfmt.FitPartition(scsiDisk{s, g.BlockSize}, g); err != nil {
		return err
	}
	if _, err := s.Command([]byte{0x35, 0, 0, 0, 0, 0, 0, 0, 0, 0}, nil, 0, 60*time.Second); err != nil {
		return fmt.Errorf("SYNCHRONIZE CACHE: %w", err)
	}
	time.Sleep(syncSettle)
	return nil
}

// MeasureData: see the package function.
func (d *Device) MeasureData() (diskfmt.Geometry, diskfmt.Extent, error) {
	if d == nil || d.disk == nil {
		return diskfmt.Geometry{}, diskfmt.Extent{}, errors.New("device.MeasureData: no iPod in disk mode open")
	}
	return MeasureData(d.disk)
}

// FitDataPartition: see the package function.
func (d *Device) FitDataPartition() error {
	if d == nil || d.disk == nil {
		return errors.New("device.FitDataPartition: no iPod in disk mode open")
	}
	return FitDataPartition(d.disk)
}
