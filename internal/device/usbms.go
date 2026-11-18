// SPDX-License-Identifier: GPL-3.0-or-later

// Port of bluewheel/flash.py's MassStorage + UpdateFirmware +
// FinalizeAndReset + sync_clock (clock excluded here; the Classic
// flasher doesn't need it for the install flow). Original: GPL-3.0-or-later.

package device

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// BulkTransferer is the slice of USBDevice MassStorage needs: two bulk
// endpoints and a clear-halt. A *USBDevice satisfies this interface;
// tests use a scripted fake.
type BulkTransferer interface {
	BulkOut(endpoint uint8, data []byte, timeout time.Duration) (int, error)
	BulkIn(endpoint uint8, length int, timeout time.Duration) ([]byte, error)
	ClearHalt(endpoint uint8) error
}

// Apple's 0xC6 updater commands.
const (
	UpdateFirmware = 0

	UpdateStart    uint8 = 0x90
	UpdateChunk    uint8 = 0x91
	UpdateEnd      uint8 = 0x92
	UpdateFinalize uint8 = 0x31

	CreateFirmwarePartition  uint8 = 0x94 // bytes 2-5: size in KiB, big-endian
	GetFirmwarePartitionSize uint8 = 0x95 // 4 bytes in: size in KiB, little-endian

	flashSector    = 4096
	flashChunk     = 8 * flashSector // same chunk size wInd3x uses
	flashDefaultTO = 10_000 * time.Millisecond
)

// USBMSProductID is the Classic's disk-mode / updater USB PID.
const USBMSProductID uint16 = 0x1261

// CommandFailed wraps any SCSI / bulk-only transport-level failure.
type CommandFailed struct{ Msg string }

func (c *CommandFailed) Error() string { return "USBMS: " + c.Msg }

// MassStorage is a USB mass-storage bulk-only transport, just enough
// for the iPod's 0xC6 updater. Create one, call UpdateFirmware for the
// flash and FinalizeAndReset to reboot.
type MassStorage struct {
	Dev   BulkTransferer
	EpIn  uint8
	EpOut uint8
	tag   uint32
}

// Command issues one CDB. dataOut and dataIn are mutually exclusive: an
// OUT phase sends dataOut, an IN phase returns dataIn bytes read, both
// omitted is a zero-data CDB. Returns the IN bytes (or empty).
func (m *MassStorage) Command(cdb []byte, dataOut []byte, dataIn int, timeout time.Duration) ([]byte, error) {
	if timeout == 0 {
		timeout = flashDefaultTO
	}
	m.tag++
	length := dataIn
	if dataOut != nil {
		length = len(dataOut)
	}
	flags := uint8(0)
	if dataIn > 0 {
		flags = 0x80
	}
	// Build the CBW: 4s + I + I + B + B + B + 16s (31 bytes total).
	cbw := make([]byte, 31)
	copy(cbw[0:4], "USBC")
	binary.LittleEndian.PutUint32(cbw[4:8], m.tag)
	binary.LittleEndian.PutUint32(cbw[8:12], uint32(length))
	cbw[12] = flags
	cbw[13] = 0            // LUN
	cbw[14] = uint8(len(cdb))
	copy(cbw[15:31], cdb)

	if _, err := m.Dev.BulkOut(m.EpOut, cbw, timeout); err != nil {
		return nil, fmt.Errorf("USBMS: send CBW: %w", err)
	}

	var received []byte
	switch {
	case dataOut != nil:
		sent, err := m.Dev.BulkOut(m.EpOut, dataOut, timeout)
		if err != nil {
			// A stalled data-out ends with a CSW once the halt is cleared.
			if !isPipeStall(err) {
				return nil, fmt.Errorf("USBMS: data OUT: %w", err)
			}
			if cerr := m.Dev.ClearHalt(m.EpOut); cerr != nil {
				return nil, fmt.Errorf("USBMS: clear halt OUT: %w", cerr)
			}
		} else if sent != len(dataOut) {
			return nil, &CommandFailed{Msg: fmt.Sprintf("wrote %d of %d bytes", sent, len(dataOut))}
		}
	case dataIn > 0:
		var err error
		received, err = m.Dev.BulkIn(m.EpIn, dataIn, timeout)
		if err != nil {
			if !isPipeStall(err) {
				return nil, fmt.Errorf("USBMS: data IN: %w", err)
			}
			if cerr := m.Dev.ClearHalt(m.EpIn); cerr != nil {
				return nil, fmt.Errorf("USBMS: clear halt IN: %w", cerr)
			}
		}
	}

	// CSW: 4s + I (tag) + I (residue) + B (status) = 13 bytes.
	csw, err := m.Dev.BulkIn(m.EpIn, 13, timeout)
	if err != nil {
		if !isPipeStall(err) {
			return nil, fmt.Errorf("USBMS: read CSW: %w", err)
		}
		if cerr := m.Dev.ClearHalt(m.EpIn); cerr != nil {
			return nil, fmt.Errorf("USBMS: clear halt IN (pre-CSW): %w", cerr)
		}
		csw, err = m.Dev.BulkIn(m.EpIn, 13, timeout)
		if err != nil {
			return nil, fmt.Errorf("USBMS: read CSW (retry): %w", err)
		}
	}
	if len(csw) != 13 {
		return nil, &CommandFailed{Msg: fmt.Sprintf("CSW is %d bytes, want 13", len(csw))}
	}
	if string(csw[0:4]) != "USBS" {
		return nil, &CommandFailed{Msg: "CSW signature invalid"}
	}
	tag := binary.LittleEndian.Uint32(csw[4:8])
	residue := binary.LittleEndian.Uint32(csw[8:12])
	status := csw[12]
	if tag != m.tag {
		return nil, &CommandFailed{Msg: fmt.Sprintf("CSW tag %d != CBW tag %d", tag, m.tag)}
	}
	if status != 0 {
		return nil, &CommandFailed{Msg: fmt.Sprintf("CDB %#x: CSW status %d", cdb[0], status)}
	}
	if dataIn > 0 && residue > 0 && int(residue) <= dataIn {
		received = received[: dataIn-int(residue)]
	}
	return received, nil
}

// SCSI issues one SCSI command (CDB) to an iPod in disk mode: over USB
// bulk-only transport (MassStorage, libusb), or through the OS's SCSI
// pass-through (Windows). dataOut and dataIn are mutually exclusive: an
// OUT phase sends dataOut, an IN phase returns dataIn bytes read, both
// omitted is a zero-data CDB. Returns the IN bytes (or empty).
type SCSI interface {
	Command(cdb []byte, dataOut []byte, dataIn int, timeout time.Duration) ([]byte, error)
}

// ipodCommand runs one of Apple's 0xC6 vendor subcommands. UpdateChunk
// uses a 10-byte CDB; everything else 16 bytes.
func ipodCommand(s SCSI, subcommand uint8, fields []byte, dataOut []byte, timeout time.Duration) ([]byte, error) {
	size := 16
	if subcommand == UpdateChunk {
		size = 10
	}
	cdb := make([]byte, size)
	cdb[0] = 0xC6
	cdb[1] = subcommand
	copy(cdb[2:], fields)
	return s.Command(cdb, dataOut, 0, timeout)
}

// UpdateFirmwareBundle writes `bundle` over the 0xC6 updater (see
// FlashFirmware).
func (m *MassStorage) UpdateFirmwareBundle(bundle []byte, progress func(percent int)) error {
	return FlashFirmware(m, bundle, progress)
}

// FinalizeAndReset finalizes the updater and ejects (see FinalizeReset).
func (m *MassStorage) FinalizeAndReset() error { return FinalizeReset(m) }

// FlashFirmware writes `bundle` over the 0xC6 updater, using
// 32 KiB chunks and sector-padding the tail. Prints progress to
// `progress` (nil to silence it).
//
// bluewheel's flash.py uses Timeout=0 (indefinite), matching wInd3x.
// We use 10 minutes here as a hard ceiling — a stalled chunk should
// fail loudly rather than hang the test forever.
func FlashFirmware(s SCSI, bundle []byte, progress func(percent int)) error {
	padded := bundle
	if m := len(padded) % flashSector; m != 0 {
		padded = append(padded, make([]byte, flashSector-m)...)
	}
	// Big-endian: subcommand field (1 byte UpdateFirmware = 0, 4 bytes length).
	startFields := []byte{UpdateFirmware,
		byte(len(bundle) >> 24), byte(len(bundle) >> 16),
		byte(len(bundle) >> 8), byte(len(bundle))}
	if _, err := ipodCommand(s, UpdateStart, startFields, nil, 10*time.Minute); err != nil {
		return fmt.Errorf("UpdateStart: %w", err)
	}
	last := -1
	for offset := 0; offset < len(padded); offset += flashChunk {
		end := offset + flashChunk
		if end > len(padded) {
			end = len(padded)
		}
		chunk := padded[offset:end]
		if progress != nil {
			pct := offset * 100 / len(padded)
			if pct != last {
				progress(pct)
				last = pct
			}
		}
		sectors := uint16(len(chunk) / flashSector)
		fields := []byte{byte(sectors >> 8), byte(sectors)} // big-endian
		if _, err := ipodCommand(s, UpdateChunk, fields, chunk, 10*time.Minute); err != nil {
			return fmt.Errorf("UpdateChunk at %#x: %w", offset, err)
		}
	}
	if progress != nil {
		progress(100)
	}
	if _, err := ipodCommand(s, UpdateEnd, nil, nil, 10*time.Minute); err != nil {
		return fmt.Errorf("UpdateEnd: %w", err)
	}
	return nil
}

// syncSettle is the pause between SYNCHRONIZE CACHE and the finalize /
// eject (bluewheel flash.py's 2 s); tests set it to 0.
var syncSettle = 2 * time.Second

// DefaultFirmwarePartitionKiB is the firmware partition size
// RecreateFirmwarePartition creates: 192 MiB, the size of a layout seen
// working on an iFlash card, room above the ~90 MiB 2.0.4 bundles. When
// OSOS opens a disk with no firmware partition it makes a 64 MiB one by
// itself (StorageDev_Open → RawMap_CreateDefault(63, 0x4000 blocks)),
// which Apple's 2.0.4 bundle (89.3 MiB) overruns.
const DefaultFirmwarePartitionKiB = 196608

// ErrFirmwarePartitionUnknown: the iPod didn't answer 0xC6 0x95, so the
// firmware partition's size is unknown. Nothing was written.
var ErrFirmwarePartitionUnknown = errors.New("the firmware partition size could not be read")

// FirmwarePartitionSize asks the updater for the firmware partition's
// size in KiB (0xC6 0x95, Scsi_GetFirmwarePartitionSize).
func FirmwarePartitionSize(s SCSI) (uint32, error) {
	cdb := make([]byte, 16)
	cdb[0], cdb[1] = 0xC6, GetFirmwarePartitionSize
	in, err := s.Command(cdb, nil, 4, flashDefaultTO)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrFirmwarePartitionUnknown, err)
	}
	if len(in) != 4 {
		return 0, fmt.Errorf("%w: %d bytes, want 4", ErrFirmwarePartitionUnknown, len(in))
	}
	return binary.LittleEndian.Uint32(in), nil
}

// firmwarePartitionNeedKiB is the room a bundle takes: the updater
// writes it from the partition's start in whole 4 KiB blocks.
func firmwarePartitionNeedKiB(bundleLen int) uint32 {
	return uint32((bundleLen+flashSector-1)/flashSector) * (flashSector / 1024)
}

// FirmwarePartitionFits asks the iPod whether a bundle of bundleLen bytes
// fits its firmware partition (0xC6 0x95; nothing is written). The updater
// writes the bundle from the partition's first block on without checking
// its end, so a bundle bigger than the partition runs into the data
// partition after it and the bootloader can't load the images past the
// end. A size of 0 or an absurdly large one doesn't fit either. An error
// wraps ErrFirmwarePartitionUnknown.
func FirmwarePartitionFits(s SCSI, bundleLen int) (sizeKiB uint32, fits bool, err error) {
	sizeKiB, err = FirmwarePartitionSize(s)
	if err != nil {
		return 0, false, err
	}
	return sizeKiB, sizeKiB >= firmwarePartitionNeedKiB(bundleLen) && sizeKiB < 4<<20, nil
}

// RecreateFirmwarePartition re-creates the firmware partition with 0xC6
// 0x94 at DefaultFirmwarePartitionKiB (or the bundle's size, if bigger),
// for a bundle that FirmwarePartitionFits says doesn't fit: the iPod
// rewrites its partition map for the disk as it is now and moves the data
// partition behind the new firmware partition, so whatever was on the data
// partition is gone. It returns the new size in KiB, read back.
func RecreateFirmwarePartition(s SCSI, bundleLen int) (after uint32, err error) {
	need := firmwarePartitionNeedKiB(bundleLen)
	size := uint32(DefaultFirmwarePartitionKiB)
	if need > size {
		size = need
	}
	fields := []byte{byte(size >> 24), byte(size >> 16), byte(size >> 8), byte(size)}
	if _, err := ipodCommand(s, CreateFirmwarePartition, fields, nil, 2*time.Minute); err != nil {
		return 0, fmt.Errorf("CreateFirmwarePartition (%d KiB): %w", size, err)
	}
	after, err = FirmwarePartitionSize(s)
	if err != nil {
		return 0, fmt.Errorf("after CreateFirmwarePartition (%d KiB): %v", size, err)
	}
	if after < need {
		return after, fmt.Errorf("the firmware partition is %d KiB after re-creating it at "+
			"%d KiB; the firmware needs %d KiB", after, size, need)
	}
	return after, nil
}

// The iPod's clock over SCSI (bluewheel flash.py --sync-clock): WRITE / READ BUFFER mode 1, 12 bytes, the command
// libgpod's ipod-time-sync sends.
var (
	clockWriteCDB = []byte{0x3B, 0x01, 0x00, 0x0C, 0, 0, 0, 0, 0x0C, 0}
	clockReadCDB  = []byte{0x3C, 0x01, 0x00, 0x0C, 0, 0, 0, 0, 0x0C, 0}
)

const clockBytes = 12

// ClockTolerance is how far the clock read back may be from this computer.
const ClockTolerance = 2 * time.Second

// clockReadbackDelay: for 1 s after a set OSOS answers reads with the value
// it was given instead of its clock, so the readback waits longer.
var clockReadbackDelay = 1500 * time.Millisecond

// ClockPayload is OSOS's 12 clock bytes for local time t: year and 0-based
// day of the year (big-endian), UTC offset in 15-minute units with DST
// included, hour, minute, second, DST flag, 3 zero bytes.
func ClockPayload(t time.Time) []byte {
	_, offset := t.Zone()
	b := make([]byte, clockBytes)
	binary.BigEndian.PutUint16(b[0:2], uint16(t.Year()))
	binary.BigEndian.PutUint16(b[2:4], uint16(t.YearDay()-1))
	b[4] = byte(int8(offset / 900))
	b[5], b[6], b[7] = byte(t.Hour()), byte(t.Minute()), byte(t.Second())
	if t.IsDST() {
		b[8] = 1
	}
	return b
}

// ClockTime decodes a clock payload: the iPod's local time, in its offset.
func ClockTime(p []byte) (time.Time, error) {
	if len(p) < 9 {
		return time.Time{}, fmt.Errorf("clock: %d bytes, want %d", len(p), clockBytes)
	}
	year, yday := int(binary.BigEndian.Uint16(p[0:2])), int(binary.BigEndian.Uint16(p[2:4]))
	if year < 1970 || year > 2100 || yday > 365 || p[5] > 23 || p[6] > 59 || p[7] > 60 {
		return time.Time{}, fmt.Errorf("clock: unreadable (% x)", p)
	}
	zone := time.FixedZone("", int(int8(p[4]))*900)
	return time.Date(year, 1, 1, int(p[5]), int(p[6]), int(p[7]), 0, zone).AddDate(0, 0, yday), nil
}

// FormatClock prints a clock payload as "2026-11-10 23:40:05 UTC+1:00".
func FormatClock(p []byte) string {
	t, err := ClockTime(p)
	if err != nil {
		return err.Error()
	}
	m := int(int8(p[4])) * 15
	sign := "+"
	if m < 0 {
		sign, m = "-", -m
	}
	s := fmt.Sprintf("%s UTC%s%d:%02d", t.Format("2006-01-02 15:04:05"), sign, m/60, m%60)
	if p[8] != 0 {
		s += " DST"
	}
	return s
}

// SyncClock sets the iPod's clock to this computer's local time, on a whole
// second, and reads it back. drift is how far the readback is from this
// computer (compare with ClockTolerance). OSOS keeps the new time in RAM and
// saves it to its Preferences only later, so a reboot right after may bring
// back the old time.
func SyncClock(s SCSI) (before, after []byte, drift time.Duration, err error) {
	if before, err = s.Command(clockReadCDB, nil, clockBytes, flashDefaultTO); err != nil {
		return nil, nil, 0, fmt.Errorf("reading the clock: %w", err)
	}
	time.Sleep(time.Second - time.Duration(time.Now().Nanosecond()))
	if _, err = s.Command(clockWriteCDB, ClockPayload(time.Now()), 0, flashDefaultTO); err != nil {
		return before, nil, 0, fmt.Errorf("setting the clock: %w", err)
	}
	time.Sleep(clockReadbackDelay)
	if after, err = s.Command(clockReadCDB, nil, clockBytes, flashDefaultTO); err != nil {
		return before, nil, 0, fmt.Errorf("reading the clock back: %w", err)
	}
	at, err := ClockTime(after)
	if err != nil {
		return before, after, 0, err
	}
	drift = time.Since(at)
	if drift < 0 {
		drift = -drift
	}
	return before, after, drift, nil
}

// FinalizeReset flushes the iPod's drive, tells the updater we're done,
// then ejects — the eject makes the iPod reboot into the new firmware.
//
// The flush is SYNCHRONIZE CACHE (10): OSOS runs the disk object's flush
// for it (Scsi_SynchronizeCache10, CDB ignored). The eject's own exit
// path doesn't flush before the reboot on every layout: bluewheel saw
// flashes that reported success and didn't take until flash.py sent it
// (2026-11-04). A failed flush is not fatal: the finalize and the eject
// still run, as they did before the flush was added.
func FinalizeReset(s SCSI) error {
	_, _ = s.Command([]byte{0x35, 0, 0, 0, 0, 0, 0, 0, 0, 0}, nil, 0, 60*time.Second)
	time.Sleep(syncSettle)
	if _, err := ipodCommand(s, UpdateFinalize, nil, nil, 30*time.Second); err != nil {
		return fmt.Errorf("UpdateFinalize: %w", err)
	}
	// Allow medium removal + Start/Stop (eject) — direct SCSI, 6-byte CDBs.
	if _, err := s.Command([]byte{0x1E, 0, 0, 0, 0, 0}, nil, 0, flashDefaultTO); err != nil {
		return fmt.Errorf("allow medium removal: %w", err)
	}
	if _, err := s.Command([]byte{0x1B, 0, 0, 0, 2, 0}, nil, 0, flashDefaultTO); err != nil {
		return fmt.Errorf("eject: %w", err)
	}
	return nil
}

// isPipeStall reports whether err is a bulk-transfer error with libusb's
// ERROR_PIPE code (endpoint stalled).
func isPipeStall(err error) bool {
	if err == nil {
		return false
	}
	// &ControlTransferError wraps the underlying libusb error; unwrap once.
	var ce *ControlTransferError
	if errors.As(err, &ce) {
		err = ce.Err
	}
	type codedErr interface{ Code() int }
	var c codedErr
	if errors.As(err, &c) {
		return c.Code() == LibusbErrPipe
	}
	return false
}

// Compile-time guard: io.EOF kept importable even if the body stops
// using io (the import is handy when adding reader-based helpers).
var _ = io.EOF
