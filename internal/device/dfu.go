// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"encoding/binary"
	"fmt"
	"time"
)

// ControlTransferer is the one hardware primitive this package needs:
// a USB control transfer. For OUT transfers (bmRequestType bit 7 = 0)
// the `data` slice is sent and the number of bytes written is returned.
// For IN transfers (bit 7 = 1) data must be sized to the requested
// length and is filled in place; the returned int is the number of
// bytes actually read (which may be less than len(data)).
//
// A ControlTransferError is returned for any libusb-level failure;
// higher layers (DFU/CallPayload) treat it as recoverable where upstream
// wInd3x does.
type ControlTransferer interface {
	Control(bmRequestType, bRequest uint8, wValue, wIndex uint16,
		data []byte, timeout time.Duration) (int, error)
}

// ControlTransferError wraps a libusb-level failure. Higher layers check
// errors.As(err, &ControlTransferError{}) rather than any concrete
// type, so the cgo binding can return its own implementation.
type ControlTransferError struct{ Err error }

func (e *ControlTransferError) Error() string { return "USB control transfer: " + e.Err.Error() }
func (e *ControlTransferError) Unwrap() error  { return e.Err }

// USB DFU 1.1 control-request codes (wInd3x/pkg/dfu).
const (
	DFUDnload    uint8 = 1
	DFUUpload    uint8 = 2
	DFUGetStatus uint8 = 3
	DFUClrStatus uint8 = 4
	DFUGetState  uint8 = 5
	DFUAbort     uint8 = 6

	DFUStateIdle uint8 = 2
)

// Timeouts matching wInd3x/pkg/dfu defaults and the trigger override.
const (
	DefaultTimeout = 5000 * time.Millisecond
	TriggerTimeout = 50 * time.Millisecond
)

const (
	bmRequestClassOut = 0x21 // host-to-device, class, interface recipient
	bmRequestClassIn  = 0xA1 // device-to-host, class, interface recipient
	bmRequestStdIn    = 0x80 // device-to-host, standard, device recipient
)

// DFUClearStatus clears any outstanding DFU error.
func DFUClearStatus(ct ControlTransferer) error {
	_, err := ct.Control(bmRequestClassOut, DFUClrStatus, 0, 0, nil, DefaultTimeout)
	return err
}

// DFUGetStatePoll reads just the current DFU state (1 byte).
func DFUGetStatePoll(ct ControlTransferer) (uint8, error) {
	buf := make([]byte, 1)
	n, err := ct.Control(bmRequestClassIn, DFUGetState, 0, 0, buf, DefaultTimeout)
	if err != nil {
		return 0, err
	}
	if n < 1 {
		return 0, fmt.Errorf("DFU GET_STATE: short read (%d bytes)", n)
	}
	return buf[0], nil
}

// DFUStatus reports the six-byte DFU status block (bStatus + 3-byte
// bwPollTimeout + bState + iString).
type DFUStatus struct {
	Err       uint8
	Timeout   time.Duration
	State     uint8
	IString   uint8
}

// DFUGetStatusPoll reads the full DFU status block.
func DFUGetStatusPoll(ct ControlTransferer) (DFUStatus, error) {
	buf := make([]byte, 6)
	n, err := ct.Control(bmRequestClassIn, DFUGetStatus, 0, 0, buf, DefaultTimeout)
	if err != nil {
		return DFUStatus{}, err
	}
	if n < 6 {
		return DFUStatus{}, fmt.Errorf("DFU GET_STATUS: short read (%d bytes)", n)
	}
	return DFUStatus{
		Err:     buf[0],
		Timeout: time.Duration(uint32(buf[1])|uint32(buf[2])<<8|uint32(buf[3])<<16) * time.Millisecond,
		State:   buf[4],
		IString: buf[5],
	}, nil
}

// DFUSendChunk issues DFU_DNLOAD with the given block number and bytes.
func DFUSendChunk(ct ControlTransferer, data []byte, blockno uint16, timeout time.Duration) error {
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	// Control takes data as the OUT buffer; zero-length sends a 0-byte DNLOAD.
	_, err := ct.Control(bmRequestClassOut, DFUDnload, blockno, 0, data, timeout)
	return err
}

// DFURecvChunk issues DFU_UPLOAD and returns the bytes received.
func DFURecvChunk(ct ControlTransferer, length int, blockno uint16, timeout time.Duration) ([]byte, error) {
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	buf := make([]byte, length)
	n, err := ct.Control(bmRequestClassIn, DFUUpload, blockno, 0, buf, timeout)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// dfuSettle brings the device back to dfuIDLE from wherever a previous
// sequence left it: DFU_ABORT (out of dfuUPLOAD_IDLE, where the bulk
// decrypt's reads leave it), then DFUClean (out of dfuERROR, where a
// stalled request leaves it).
func dfuSettle(ct ControlTransferer) error {
	_, _ = ct.Control(bmRequestClassOut, DFUAbort, 0, 0, nil, DefaultTimeout)
	return DFUClean(ct)
}

// DFUClean clears the error and asserts the device is in the idle state.
// wInd3x/pkg/dfu does the same two-step before every CallPayload.
func DFUClean(ct ControlTransferer) error {
	if err := DFUClearStatus(ct); err != nil {
		return err
	}
	st, err := DFUGetStatePoll(ct)
	if err != nil {
		return err
	}
	if st != DFUStateIdle {
		return fmt.Errorf("DFU clean: state = %d, want %d (idle)", st, DFUStateIdle)
	}
	return nil
}

// GetStringDescriptor reads USB string descriptor `index` in English
// (langid 0x0409). Returns the decoded UTF-16 LE string.
func GetStringDescriptor(ct ControlTransferer, index uint8) (string, error) {
	buf := make([]byte, 255)
	n, err := ct.Control(bmRequestStdIn, 6, 0x0300|uint16(index), 0x0409, buf, DefaultTimeout)
	if err != nil {
		return "", err
	}
	if n < 2 || buf[1] != 0x03 {
		return "", nil
	}
	// bLength (buf[0]) bounds the descriptor; subtract the 2-byte header.
	strLen := int(buf[0]) - 2
	if strLen < 0 {
		strLen = 0
	}
	if strLen > n-2 {
		strLen = n - 2
	}
	// UTF-16 LE pairs.
	if strLen%2 != 0 {
		strLen--
	}
	pairs := make([]uint16, strLen/2)
	for i := range pairs {
		pairs[i] = binary.LittleEndian.Uint16(buf[2+i*2 : 4+i*2])
	}
	return string(utf16Decode(pairs)), nil
}

func utf16Decode(pairs []uint16) []rune {
	// Minimal UCS-2-ish decode: we don't expect surrogates for the "haxed
	// dfu" / "iPod" strings the device reports, so one rune per code unit
	// is fine. If a real surrogate ever shows up, the fallback lands at
	// U+FFFD, not a crash.
	out := make([]rune, len(pairs))
	for i, p := range pairs {
		if p >= 0xD800 && p <= 0xDFFF {
			out[i] = '�'
			continue
		}
		out[i] = rune(p)
	}
	return out
}
