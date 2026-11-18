// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"time"
)

// fakeBulk is a scripted BulkTransferer. OUT transfers record their
// bytes; IN transfers return the next scripted reply.
type fakeBulk struct {
	t       *testing.T
	inReply [][]byte // FIFO of IN replies
	outs    [][]byte // FIFO of what was sent on OUT (one entry per transfer)
	halts   []uint8  // ClearHalt log
}

func (f *fakeBulk) BulkOut(endpoint uint8, data []byte, timeout time.Duration) (int, error) {
	f.outs = append(f.outs, append([]byte(nil), data...))
	return len(data), nil
}
func (f *fakeBulk) BulkIn(endpoint uint8, length int, timeout time.Duration) ([]byte, error) {
	if len(f.inReply) == 0 {
		f.t.Fatalf("fakeBulk: unexpected BulkIn(ep=%#x, len=%d)", endpoint, length)
	}
	reply := f.inReply[0]
	f.inReply = f.inReply[1:]
	if len(reply) > length {
		reply = reply[:length]
	}
	return reply, nil
}
func (f *fakeBulk) ClearHalt(endpoint uint8) error { f.halts = append(f.halts, endpoint); return nil }

// mkCSW returns a USBS CSW with the given tag + status.
func mkCSW(tag uint32, status uint8) []byte {
	b := make([]byte, 13)
	copy(b[0:4], "USBS")
	binary.LittleEndian.PutUint32(b[4:8], tag)
	binary.LittleEndian.PutUint32(b[8:12], 0) // residue
	b[12] = status
	return b
}

func TestMassStorageCommandBuildsCBW(t *testing.T) {
	fake := &fakeBulk{t: t, inReply: [][]byte{mkCSW(1, 0)}}
	m := &MassStorage{Dev: fake, EpIn: 0x81, EpOut: 0x01}

	_, err := m.Command([]byte{0x12, 0, 0, 0, 0, 0}, nil, 0, 0)
	if err != nil {
		t.Fatalf("Command: %v", err)
	}
	if len(fake.outs) != 1 {
		t.Fatalf("got %d OUT transfers; want 1 (CBW only)", len(fake.outs))
	}
	cbw := fake.outs[0]
	if len(cbw) != 31 {
		t.Fatalf("CBW len = %d; want 31", len(cbw))
	}
	if string(cbw[0:4]) != "USBC" {
		t.Errorf("CBW signature = %q; want USBC", string(cbw[0:4]))
	}
	if binary.LittleEndian.Uint32(cbw[4:8]) != 1 {
		t.Errorf("CBW tag = %d; want 1", binary.LittleEndian.Uint32(cbw[4:8]))
	}
	if binary.LittleEndian.Uint32(cbw[8:12]) != 0 {
		t.Errorf("CBW data length = %d; want 0", binary.LittleEndian.Uint32(cbw[8:12]))
	}
	if cbw[12] != 0 {
		t.Errorf("CBW flags = %#x; want 0", cbw[12])
	}
	if cbw[14] != 6 {
		t.Errorf("CBW CDB length = %d; want 6", cbw[14])
	}
	if !bytes.Equal(cbw[15:21], []byte{0x12, 0, 0, 0, 0, 0}) {
		t.Errorf("CBW CDB[0:6] = %x; want 12 00 00 00 00 00", cbw[15:21])
	}
}

func TestMassStorageCommandRefusesBadCSW(t *testing.T) {
	// Signature != USBS.
	bad := make([]byte, 13)
	copy(bad[0:4], "NOPE")
	fake := &fakeBulk{t: t, inReply: [][]byte{bad}}
	m := &MassStorage{Dev: fake, EpIn: 0x81, EpOut: 0x01}
	if _, err := m.Command([]byte{0x12, 0, 0, 0, 0, 0}, nil, 0, 0); err == nil {
		t.Fatal("Command accepted CSW with bad signature")
	}
	// Mismatched tag.
	fake = &fakeBulk{t: t, inReply: [][]byte{mkCSW(42, 0)}}
	m = &MassStorage{Dev: fake, EpIn: 0x81, EpOut: 0x01}
	if _, err := m.Command([]byte{0x12, 0, 0, 0, 0, 0}, nil, 0, 0); err == nil {
		t.Fatal("Command accepted CSW with wrong tag")
	}
	// Non-zero status.
	fake = &fakeBulk{t: t, inReply: [][]byte{mkCSW(1, 1)}}
	m = &MassStorage{Dev: fake, EpIn: 0x81, EpOut: 0x01}
	if _, err := m.Command([]byte{0x12, 0, 0, 0, 0, 0}, nil, 0, 0); err == nil {
		t.Fatal("Command accepted CSW with non-zero status")
	}
}

func TestUpdateFirmwareBundleSequence(t *testing.T) {
	// A tiny bundle, 10 KB → one 32-KB chunk's worth after padding
	// (one UpdateChunk), plus Start + End.
	bundle := make([]byte, 10*1024)
	for i := range bundle {
		bundle[i] = byte(i)
	}

	fake := &fakeBulk{t: t}
	// Reply with a USBS CSW per command. CBW tag counter in MassStorage
	// goes 1, 2, 3 for Start, Chunk, End.
	fake.inReply = [][]byte{mkCSW(1, 0), mkCSW(2, 0), mkCSW(3, 0)}
	m := &MassStorage{Dev: fake, EpIn: 0x81, EpOut: 0x01}

	if err := m.UpdateFirmwareBundle(bundle, nil); err != nil {
		t.Fatalf("UpdateFirmwareBundle: %v", err)
	}

	// Expected OUT transfers:
	//   #0 CBW(UpdateStart)
	//   #1 CBW(UpdateChunk)   — data_out: 1 sector = 4096 bytes padded?
	//                            actually bundle rounds up to 4096 * n; our 10240
	//                            rounds to 12288 (3 sectors = 12 KiB). Chunk = 32 KiB,
	//                            so one chunk carries all 12 KiB.
	//   #2 chunk payload      — the 12 KiB
	//   #3 CBW(UpdateEnd)
	// Total 4 OUT transfers.
	if n := len(fake.outs); n != 4 {
		t.Fatalf("got %d OUT transfers; want 4", n)
	}

	// CBW #0: UpdateStart with big-endian (U8 UpdateFirmware=0, U32 length=10240).
	startCBW := fake.outs[0]
	if startCBW[15] != 0xC6 || startCBW[16] != UpdateStart {
		t.Fatalf("start CBW CDB[0:2] = %x; want c6 90", startCBW[15:17])
	}
	// bytes[17] = UpdateFirmware (0), then 32-bit BE length.
	if startCBW[17] != UpdateFirmware {
		t.Errorf("start: UpdateFirmware byte = %d; want 0", startCBW[17])
	}
	wantLen := uint32(len(bundle))
	gotLen := uint32(startCBW[18])<<24 | uint32(startCBW[19])<<16 |
		uint32(startCBW[20])<<8 | uint32(startCBW[21])
	if gotLen != wantLen {
		t.Errorf("start: length BE = %d; want %d", gotLen, wantLen)
	}

	// CBW #1: UpdateChunk, 10-byte CDB.
	chunkCBW := fake.outs[1]
	if chunkCBW[14] != 10 {
		t.Errorf("chunk CDB length = %d; want 10", chunkCBW[14])
	}
	if chunkCBW[15] != 0xC6 || chunkCBW[16] != UpdateChunk {
		t.Errorf("chunk CDB[0:2] = %x; want c6 91", chunkCBW[15:17])
	}
	// Sector count big-endian; 12 KiB / 4 KiB = 3.
	sectors := uint16(chunkCBW[17])<<8 | uint16(chunkCBW[18])
	if sectors != 3 {
		t.Errorf("chunk: sector count = %d; want 3", sectors)
	}
	// Transfer length (CBW bytes 8..11, LE) matches the data.
	dataLen := binary.LittleEndian.Uint32(chunkCBW[8:12])
	if dataLen != 3*flashSector {
		t.Errorf("chunk CBW length = %d; want %d", dataLen, 3*flashSector)
	}

	// Payload: the bundle + zero pad to a sector multiple.
	payload := fake.outs[2]
	if len(payload) != 3*flashSector {
		t.Fatalf("chunk payload = %d bytes; want %d", len(payload), 3*flashSector)
	}
	if !bytes.Equal(payload[:len(bundle)], bundle) {
		t.Error("chunk payload doesn't start with the bundle bytes")
	}
	for i, b := range payload[len(bundle):] {
		if b != 0 {
			t.Fatalf("chunk payload pad byte %d = %#x; want 0", i, b)
			break
		}
	}

	// CBW #3: UpdateEnd.
	endCBW := fake.outs[3]
	if endCBW[15] != 0xC6 || endCBW[16] != UpdateEnd {
		t.Errorf("end CDB[0:2] = %x; want c6 92", endCBW[15:17])
	}
}

func TestUpdateFirmwareBundleReportsProgress(t *testing.T) {
	bundle := make([]byte, 64*1024) // two 32-KB chunks
	fake := &fakeBulk{t: t}
	for i := 0; i < 1+2+1; i++ { // Start + 2 chunks + End = 4 CSWs
		fake.inReply = append(fake.inReply, mkCSW(uint32(i+1), 0))
	}
	m := &MassStorage{Dev: fake, EpIn: 0x81, EpOut: 0x01}

	var seen []int
	if err := m.UpdateFirmwareBundle(bundle, func(p int) { seen = append(seen, p) }); err != nil {
		t.Fatalf("UpdateFirmwareBundle: %v", err)
	}
	if len(seen) == 0 || seen[len(seen)-1] != 100 {
		t.Fatalf("progress ticks = %v; expected final 100", seen)
	}
}

func TestFinalizeAndResetSequence(t *testing.T) {
	syncSettle = 0
	fake := &fakeBulk{t: t, inReply: [][]byte{mkCSW(1, 0), mkCSW(2, 0), mkCSW(3, 0), mkCSW(4, 0)}}
	m := &MassStorage{Dev: fake, EpIn: 0x81, EpOut: 0x01}
	if err := m.FinalizeAndReset(); err != nil {
		t.Fatalf("FinalizeAndReset: %v", err)
	}
	if n := len(fake.outs); n != 4 {
		t.Fatalf("got %d OUT transfers; want 4 (SyncCache + Finalize + PreventAllow + Start/Stop)", n)
	}
	if fake.outs[0][15] != 0x35 {
		t.Errorf("SYNCHRONIZE CACHE CDB[0] = %#x; want 0x35", fake.outs[0][15])
	}
	fake.outs = fake.outs[1:]
	if fake.outs[0][15] != 0xC6 || fake.outs[0][16] != UpdateFinalize {
		t.Errorf("Finalize CDB = %x; want c6 31", fake.outs[0][15:17])
	}
	if fake.outs[1][15] != 0x1E {
		t.Errorf("Prevent/Allow CDB[0] = %#x; want 0x1E", fake.outs[1][15])
	}
	if fake.outs[2][15] != 0x1B {
		t.Errorf("Start/Stop CDB[0] = %#x; want 0x1B", fake.outs[2][15])
	}
	if fake.outs[2][19] != 2 {
		t.Errorf("Start/Stop CDB[4] = %#x; want 2 (eject)", fake.outs[2][19])
	}
}

// Sanity: errors.As still unwraps our error type without a trailing nil.
func TestCommandFailedIsAnError(t *testing.T) {
	var err error = &CommandFailed{Msg: "test"}
	var cf *CommandFailed
	if !errors.As(err, &cf) {
		t.Fatal("errors.As should match *CommandFailed")
	}
	if cf.Msg != "test" {
		t.Errorf("Msg = %q", cf.Msg)
	}
}
