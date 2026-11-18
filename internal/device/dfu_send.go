// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"time"
)

// dfudebug prints one line of DFU debug when WHEELHOUSE_DFU_DEBUG=1.
func dfudebug(format string, args ...any) {
	if os.Getenv("WHEELHOUSE_DFU_DEBUG") == "1" {
		fmt.Fprintf(os.Stderr, "    [dfu] "+format+"\n", args...)
	}
}

// DFU 1.1 state enum (same values wInd3x / mks5lboot use).
const (
	DFUStateAppIdle            uint8 = 0
	DFUStateAppDetach          uint8 = 1
	// DFUStateIdle = 2 lives in dfu.go
	DFUStateDnloadSync         uint8 = 3
	DFUStateDnBusy             uint8 = 4
	DFUStateDnloadIdle         uint8 = 5
	DFUStateManifestSync       uint8 = 6
	DFUStateManifest           uint8 = 7
	DFUStateManifestWaitReset  uint8 = 8
	DFUStateUploadIdle         uint8 = 9
	DFUStateError              uint8 = 10

	// DFUPacketSize is the DFU DNLOAD chunk size (wTransferSize).
	DFUPacketSize = 2048
)

// SendDFUImage uploads `img` (an IMG1 '8702' blob, e.g. freeboot's
// install.dfu) through the DFU DNLOAD state machine:
//
//   1. Append the standard IEEE CRC32 of `img` as a little-endian uint32
//      (freeboot's installer verifies this).
//   2. Make sure the device is in dfuIDLE.
//   3. DNLOAD each 2048-byte block with a monotonic block number; after
//      each, GETSTATUS and expect dfuDNLOAD_IDLE. Sleep bwPollTimeout.
//   4. Send a zero-length DNLOAD to signal end-of-transfer; state
//      transitions to dfuMANIFEST(-SYNC).
//   5. Poll GETSTATUS until dfuMANIFEST*, a USB error (device
//      re-enumerating), or a terminal non-manifest state.
//
// Returns nil when the device accepted the image.
func SendDFUImage(ct ControlTransferer, img []byte) error {
	return SendDFUImageBlocks(ct, img, DFUPacketSize)
}

// SendDFUImageBlocks is SendDFUImage with DNLOAD blocks of blockSize
// bytes. Apple's WTF recovery loader is sent the recovery firmware in
// 0x400-byte blocks (WTFPacketSize), as wInd3x sends it.
func SendDFUImageBlocks(ct ControlTransferer, img []byte, blockSize int) error {
	if blockSize <= 0 {
		return fmt.Errorf("SendDFUImage: block size %d", blockSize)
	}
	if len(img) < 4 || string(img[:4]) != IMG1Magic {
		return fmt.Errorf("SendDFUImage: input is not an IMG1 '8702' blob")
	}

	// Refuse to send install.dfu into a device that's still in
	// haxed-DFU — the HAX handler steers DNLOADed bytes to the CallPayload
	// buffer and never runs the IMG1 loader. Freeboot's installer
	// then quietly does nothing (no CRC check, no beep, no reset).
	if s, err := GetStringDescriptor(ct, 2); err == nil {
		dfudebug("product string = %q", s)
		if s == ProductStringHaxed {
			dfudebug("refused: product string %q", s)
			return errors.New("the iPod needs a fresh start in DFU mode; nothing was sent: unplug " +
				"it, hold Menu+Select about 8 seconds until the screen goes blank, plug it back in " +
				"and try again")
		}
	}

	// mks5lboot's `ipoddfu_send` appends `~checksum` where its own
	// `crc32()` already returned `~raw_crc` (= standard IEEE CRC32).
	// Net: the bytes on the wire are `~standard_crc`. Go's
	// `crc32.ChecksumIEEE` returns the already-complemented standard
	// value, so we need to invert it once more here to match.
	crc := ^crc32.ChecksumIEEE(img)
	buf := make([]byte, len(img)+4)
	copy(buf, img)
	binary.LittleEndian.PutUint32(buf[len(img):], crc)
	blocks := (len(buf) + blockSize - 1) / blockSize
	dfudebug("image %d bytes + ~crc32 %08x → upload %d bytes in %d DNLOADs of %d bytes",
		len(img), crc, len(buf), blocks, blockSize)

	st, err := DFUGetStatePoll(ct)
	if err != nil {
		return fmt.Errorf("SendDFUImage: GET_STATE: %w", err)
	}
	dfudebug("initial state = %d", st)
	if st != DFUStateIdle {
		// Try one DFUClean to recover a stuck device, then re-check.
		if cerr := DFUClean(ct); cerr != nil {
			return fmt.Errorf("SendDFUImage: device in state %d, clean failed: %w", st, cerr)
		}
		st2, cerr := DFUGetStatePoll(ct)
		if cerr != nil {
			return fmt.Errorf("SendDFUImage: GET_STATE after clean: %w", cerr)
		}
		dfudebug("state after clean = %d", st2)
		if st2 != DFUStateIdle {
			return fmt.Errorf("SendDFUImage: cannot start DNLOAD, state = %d (want %d = dfuIDLE)",
				st2, DFUStateIdle)
		}
	}

	var block uint16
	for offset := 0; offset < len(buf); offset += blockSize {
		end := offset + blockSize
		if end > len(buf) {
			end = len(buf)
		}
		if err := DFUSendChunk(ct, buf[offset:end], block, DefaultTimeout); err != nil {
			return fmt.Errorf("SendDFUImage: DNLOAD block %d: %w", block, err)
		}
		// Handshake per DFU 1.1: GET_STATUS repeatedly, sleeping the
		// returned bwPollTimeout between polls, until the device leaves
		// dfuDNBUSY and settles at dfuDNLOAD_IDLE. mks5lboot does the
		// same (see dfuapi_send_packet).
		var finalStat DFUStatus
		for pollCount := 0; ; pollCount++ {
			stat, err := DFUGetStatusPoll(ct)
			if err != nil {
				return fmt.Errorf("SendDFUImage: GET_STATUS after block %d: %w", block, err)
			}
			if stat.State == DFUStateDnloadIdle || stat.State == DFUStateDnloadSync {
				finalStat = stat
				break
			}
			if stat.State != DFUStateDnBusy {
				return fmt.Errorf("SendDFUImage: block %d: state %d (status %d)",
					block, stat.State, stat.Err)
			}
			if pollCount > 200 {
				return fmt.Errorf("SendDFUImage: block %d: stuck in dfuDNBUSY after %d polls",
					block, pollCount)
			}
			sleep := stat.Timeout
			if sleep <= 0 {
				sleep = 10 * time.Millisecond
			}
			time.Sleep(sleep)
		}
		// A non-zero bStatus means the device hit a problem even if
		// the state looks happy. Surface it.
		if finalStat.Err != 0 {
			return fmt.Errorf("SendDFUImage: block %d: bStatus %d, state %d",
				block, finalStat.Err, finalStat.State)
		}
		if block%8 == 0 || int(block)+1 == blocks {
			dfudebug("block %d: state %d, bStatus %d", block, finalStat.State, finalStat.Err)
		}
		block++
	}

	// Zero-length DNLOAD — signals end-of-transfer.
	dfudebug("sending ZLP as DNLOAD block %d", block)
	if err := DFUSendChunk(ct, nil, block, DefaultTimeout); err != nil {
		var ce *ControlTransferError
		if errors.As(err, &ce) {
			dfudebug("ZLP USB error (treating as device re-enumerated / payload running): %v", err)
			return nil
		}
		return fmt.Errorf("SendDFUImage: DNLOAD ZLP: %w", err)
	}
	// After the ZLP, the device typically transitions dfuDNLOAD_IDLE →
	// dfuDNBUSY (verifying) → dfuMANIFEST_SYNC → dfuMANIFEST (payload
	// running) and may re-enumerate. Poll GET_STATUS, honouring
	// bwPollTimeout, until we see a terminal state or a USB error
	// (the device detached because the payload is running).
	for pollCount := 0; ; pollCount++ {
		stat, err := DFUGetStatusPoll(ct)
		if err != nil {
			dfudebug("post-ZLP #%d USB error — device re-enumerated, payload likely running: %v",
				pollCount, err)
			return nil
		}
		dfudebug("post-ZLP #%d: state %d, bStatus %d, bwPollTimeout %s",
			pollCount, stat.State, stat.Err, stat.Timeout)
		switch stat.State {
		case DFUStateManifest, DFUStateManifestSync, DFUStateManifestWaitReset:
			return nil
		case DFUStateDnBusy, DFUStateDnloadSync:
			// Still processing — wait and poll again.
			if pollCount > 200 {
				return fmt.Errorf("SendDFUImage: post-ZLP stuck in state %d after %d polls",
					stat.State, pollCount)
			}
			sleep := stat.Timeout
			if sleep <= 0 {
				sleep = 10 * time.Millisecond
			}
			time.Sleep(sleep)
			continue
		case DFUStateIdle:
			if stat.Err == 0 {
				return fmt.Errorf("SendDFUImage: device returned to dfuIDLE after ZLP " +
					"with bStatus 0 — the IMG1 was not accepted (bad CRC? wrong format?). " +
					"Expected dfuMANIFEST")
			}
			return fmt.Errorf("SendDFUImage: device in dfuIDLE with bStatus %d after ZLP",
				stat.Err)
		default:
			return fmt.Errorf("SendDFUImage: post-ZLP state %d (bStatus %d)",
				stat.State, stat.Err)
		}
	}
}
