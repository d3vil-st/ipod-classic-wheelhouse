// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
)

// memDisk is an iPod's disk over SCSI: READ CAPACITY, READ and WRITE (10),
// SYNCHRONIZE CACHE; blocks never written read as zeros.
type memDisk struct {
	blocks uint32
	bs     int
	data   map[uint32][]byte
	synced int
	fail   map[uint32]bool // LBAs whose read fails
}

func (m *memDisk) Command(cdb, out []byte, in int, _ time.Duration) ([]byte, error) {
	switch cdb[0] {
	case 0x25:
		b := make([]byte, 8)
		binary.BigEndian.PutUint32(b[0:], m.blocks-1)
		binary.BigEndian.PutUint32(b[4:], uint32(m.bs))
		return b, nil
	case 0x28, 0x2A:
		lba, n := binary.BigEndian.Uint32(cdb[2:]), int(binary.BigEndian.Uint16(cdb[7:]))
		if uint64(lba)+uint64(n) > uint64(m.blocks) {
			return nil, errors.New("LBA out of range")
		}
		if cdb[0] == 0x2A {
			if len(out) != n*m.bs {
				return nil, errors.New("WRITE: wrong length")
			}
			for i := 0; i < n; i++ {
				m.data[lba+uint32(i)] = bytes.Clone(out[i*m.bs : (i+1)*m.bs])
			}
			return nil, nil
		}
		buf := make([]byte, n*m.bs)
		for i := 0; i < n; i++ {
			if m.fail[lba+uint32(i)] {
				return nil, errors.New("medium error")
			}
			copy(buf[i*m.bs:], m.data[lba+uint32(i)])
		}
		return buf, nil
	case 0x35:
		m.synced++
		return nil, nil
	}
	return nil, errors.New("unexpected command")
}

func TestFormatDataOverSCSI(t *testing.T) {
	old := syncSettle
	syncSettle = 0
	defer func() { syncSettle = old }()
	m := &memDisk{blocks: 1 << 20, bs: 4096, data: map[uint32][]byte{}}
	if c, err := ProbeData(m); err != nil || !c.Blank {
		t.Fatalf("an empty disk: %+v, %v", c, err)
	}
	var last float64
	g, err := FormatData(m, diskfmt.FAT32, func(f float64) { last = f })
	if err != nil {
		t.Fatal(err)
	}
	if g.Blocks != 1<<20 || g.BlockSize != 4096 || last != 1 || m.synced != 1 {
		t.Errorf("geometry %+v, progress %v, %d flushes", g, last, m.synced)
	}
	if c, err := ProbeData(m); err != nil || c.Blank {
		t.Fatalf("after the format: %+v, %v", c, err)
	}
	if boot := m.data[256]; string(boot[82:87]) != "FAT32" {
		t.Errorf("no FAT32 boot sector at block 256")
	}
}

// CheckDataView refuses a disk shown from its raw block 0 (the firmware
// just flashed is at block 63), and one whose block 0 doesn't read.
func TestCheckDataView(t *testing.T) {
	firmware := bytes.Repeat([]byte("{{~~  /-----\\   "), 1024)
	m := &memDisk{blocks: 1 << 20, bs: 4096, data: map[uint32][]byte{}}
	if err := CheckDataView(m, firmware); err != nil {
		t.Fatalf("the music partition's area: %v", err)
	}
	m.data[63] = bytes.Clone(firmware[:4096])
	if err := CheckDataView(m, firmware); !errors.Is(err, ErrRawDataView) {
		t.Fatalf("the whole disk: %v", err)
	}
	m.data[63][100] ^= 1
	m.fail = map[uint32]bool{0: true}
	if err := CheckDataView(m, firmware); err == nil || errors.Is(err, ErrRawDataView) {
		t.Fatalf("block 0 unreadable: %v", err)
	}
}
