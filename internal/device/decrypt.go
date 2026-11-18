// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// DecryptBytes GKEY-decrypts `ciphertext` block-by-block via the on-
// chip AES engine, following the wInd3x CBC-chained scheme the Nano3G
// decrypt payload implements. Returns the plaintext (0x30-aligned —
// wInd3x does the same, carrying the decryption of any CBC-chained
// zero padding at the tail).
//
// progress, when non-nil, is called periodically with a value in [0, 1].
func DecryptBytes(ct ControlTransferer, ciphertext []byte, progress func(float64)) ([]byte, error) {
	var buf bytesBuffer
	if err := DecryptBytesResume(ct, ciphertext, &buf, 0, progress); err != nil {
		return nil, err
	}
	return buf.b, nil
}

// bytesBuffer is a tiny non-growing writer so the no-resume path
// avoids pulling in bytes.Buffer / its fmt surface.
type bytesBuffer struct{ b []byte }

func (bb *bytesBuffer) Write(p []byte) (int, error) {
	bb.b = append(bb.b, p...)
	return len(p), nil
}

// DecryptBytesResume decrypts `ciphertext` starting at block
// `startBlock` (0-indexed, each block = 0x30 bytes of plaintext),
// streaming the plaintext bytes to `w`. Lets a caller resume an
// interrupted decrypt by pointing w at an append-opened partial file
// and setting startBlock to the partial's length in whole 0x30
// chunks. Totals for progress reporting are block-count based, so a
// resumed call's progress line still climbs 0 → 1 over the whole
// ciphertext (not just the remaining portion).
//
// progress is called after every 128 blocks and at the end.
func DecryptBytesResume(ct ControlTransferer, ciphertext []byte, w interface{ Write([]byte) (int, error) }, startBlock int, progress func(float64)) error {
	return DecryptBlockRange(ct, ciphertext, w, startBlock, (len(ciphertext)+0x2F)/0x30, progress)
}

// DecryptBlockRange decrypts blocks [startBlock, endBlock) of ciphertext
// (0x30 plaintext bytes each). CBC decryption is random access -- block n
// needs only the 0x10 ciphertext bytes before it -- so any range can be
// decrypted on its own (the lba48 donor pieces are a few blocks of a
// 10 MB osos).
func DecryptBlockRange(ct ControlTransferer, ciphertext []byte, w interface{ Write([]byte) (int, error) }, startBlock, endBlock int, progress func(float64)) error {
	total := len(ciphertext)
	// Round up — a short tail block gets zero-padded in-memory, matching
	// wInd3x's own convention of yielding one extra 0x30 chunk at the end.
	totalBlocks := (total + 0x2F) / 0x30
	if startBlock < 0 || startBlock > endBlock || endBlock > totalBlocks {
		return fmt.Errorf("decrypt: blocks [%d, %d) out of range [0, %d]", startBlock, endBlock, totalBlocks)
	}
	for block := startBlock; block < endBlock; block++ {
		ix := block * 0x30
		end := ix + 0x30
		if end > total {
			end = total
		}
		chunk := make([]byte, 0x30)
		copy(chunk, ciphertext[ix:end])
		data := make([]byte, 0x40)
		if block == 0 {
			copy(data, chunk)
			// last 0x10 bytes stay zero (IV)
		} else {
			// CBC chain: previous block's last 0x10 ciphertext bytes are
			// the first 0x10 of this request.
			copy(data[0x00:0x10], ciphertext[ix-0x10:ix])
			copy(data[0x10:0x40], chunk)
		}
		res, err := decryptTrigger(ct, data)
		if err != nil {
			return fmt.Errorf("decrypt: block %d: %w", block, err)
		}
		if len(res) < 0x40 {
			return fmt.Errorf("decrypt: short response at block %d (%d bytes)", block, len(res))
		}
		var plain []byte
		if block == 0 {
			plain = res[0x00:0x30]
		} else {
			plain = res[0x10:0x40]
		}
		if _, werr := w.Write(plain); werr != nil {
			return fmt.Errorf("decrypt: write block %d: %w", block, werr)
		}
		if progress != nil && ((block+1)%128 == 0 || block+1 == totalBlocks) {
			progress(float64(block+1) / float64(totalBlocks))
		}
		if (block+1)%128 == 0 {
			if err := checkAbort(); err != nil {
				return err // the .part keeps what is done: the next run resumes
			}
		}
	}
	if progress != nil {
		progress(1.0)
	}
	return nil
}

// decryptTrigger runs one 0x40-byte decrypt via the DecryptN3GPayload
// CallPayload. Retries up to 10 times, as upstream decrypt.Trigger does — the
// first attempt after a device reset occasionally times out.
//
// Default path: no pre-CallPayload DFUClean (saves 2 USB control transfers
// per block, ~28% of the 7-transfer baseline). The DFUClean inside
// CallPayload still runs right after the DNLOAD, so DNLOAD-state recovery
// stays in place; we just stop doubling it up. The 10-retry loop
// below is the backstop if a device misses it (upstream wInd3x
// behaviour on error).
//
// Safe path (set WHEELHOUSE_DECRYPT_SAFE=1): re-adds the pre-CallPayload
// DFUClean from bluewheel commit ec1f24a — some devices observed
// landing in a non-idle state after the previous decrypt's UPLOAD
// and needing a fresh clean before the next DNLOAD. Use when the
// default path shows retry churn.
func decryptTrigger(ct ControlTransferer, ct40 []byte) ([]byte, error) {
	if len(ct40) != 0x40 {
		return nil, fmt.Errorf("decryptTrigger: block must be 0x40 bytes, got %d", len(ct40))
	}
	safe := os.Getenv("WHEELHOUSE_DECRYPT_SAFE") == "1"
	// An iPod whose bulk reads failed (ErrBulkUnreadable) is left mid-
	// upload after each call: a DFUClean before every block saves it a
	// failed DNLOAD and a retry each time (measured: 32 ms a block, no
	// retries, against 33 ms with one retry each).
	cleanFirst := safe || bulkUnreadable.Load()
	// Shorter retry sleep on the fast path — if retries are needed
	// ~5% of the time, 100ms × hundreds of retries adds minutes. 25ms
	// is still enough for a transient state-machine hiccup to settle.
	retrySleep := 25 * time.Millisecond
	if safe {
		retrySleep = 100 * time.Millisecond
	}
	var last error
	for i := 0; i < 10; i++ {
		// A retry first brings the device back to idle: the failed request
		// may have left it stalled (dfuERROR) or mid-upload.
		if cleanFirst || i > 0 {
			settle := DFUClean
			if i > 0 {
				settle = dfuSettle
			}
			if err := settle(ct); err != nil {
				last = err
				var ce *ControlTransferError
				if !errors.As(err, &ce) && !isCleanErr(err) {
					return nil, err
				}
				time.Sleep(retrySleep)
				continue
			}
		}
		res, err := CallPayload(ct, DecryptN3GPayload, ct40)
		if err == nil {
			return res, nil
		}
		last = err
		// Only retry on a USB-level or clean-step failure; anything else
		// (a size-check error, say) is deterministic and bubbles up.
		var ce *ControlTransferError
		if !errors.As(err, &ce) && !isCleanErr(err) {
			return nil, err
		}
		time.Sleep(retrySleep)
	}
	return nil, fmt.Errorf("decrypt: out of retries (%v)", last)
}

func isCleanErr(err error) bool {
	// DFUClean returns a plain fmt.Errorf with "DFU clean: " prefix.
	// Match it loosely rather than with a sentinel so cgo-wrapped
	// errors stay matchable.
	return err != nil && (contains(err.Error(), "DFU clean") || contains(err.Error(), "clean:"))
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	n, m := len(s), len(sub)
	if m == 0 {
		return 0
	}
	for i := 0; i+m <= n; i++ {
		if s[i:i+m] == sub {
			return i
		}
	}
	return -1
}

// DecryptIMG1 decrypts an encrypted IMG1 and returns the plaintext as
// an unsigned IMG1 (byte-identical to `wInd3x decrypt` output for
// Nano3G/Classic).
func DecryptIMG1(ct ControlTransferer, img1 []byte, progress func(float64)) ([]byte, error) {
	hdr, body, err := ParseIMG1(img1)
	if err != nil {
		return nil, err
	}
	plaintext, err := DecryptBytes(ct, body, progress)
	if err != nil {
		return nil, err
	}
	return MakeUnsignedIMG1N3G(hdr.Entrypoint, plaintext), nil
}
