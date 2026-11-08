// SPDX-License-Identifier: GPL-3.0-only

// Port of bluewheel/flash.py's MassStorage + UpdateFirmware +
// FinalizeAndReset + sync_clock (clock excluded here; the Classic
// flasher doesn't need it for the install flow). Original: GPL-3.0-only.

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

// FinalizeReset tells the updater we're done, then ejects — the
// eject makes the iPod reboot into the new firmware.
func FinalizeReset(s SCSI) error {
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
