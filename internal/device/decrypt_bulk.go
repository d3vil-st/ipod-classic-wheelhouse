// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

// DecryptN3GPayloadBulk8 is the bulk-decrypt Nano3G/Classic payload.
// One CallPayload call decrypts 8 × 0x40-byte ciphertext slots in place at
// DFUBufAddr by looping `0x20001f04(DFUBufAddr + i*0x40, 0x40, 1, 0, 0)`
// for i in 0..7 (IV reset every call), then calls the standard
// 0x40-sized HandlerFooter to return slot 0's plaintext.
//
// The remaining slots (1..7) are read with a follow-up DFU_UPLOAD —
// an earlier attempt to widen HandlerFooter to 0x200 bytes timed out
// because `0x2000aa40`'s inner `min(size, 0x40)` length only arms
// one DMA packet, and continuation packets require the control-
// transfer dispatcher's ISR (which our `bx LR → 0x200048d4` return
// path doesn't give a chance to fire). DFU_UPLOAD runs through
// the dispatcher proper, so multi-packet comes back cleanly.
//
// 124 bytes of ARM32 (one AES-engine loop + standard HandlerFooter).
// Assembled via wInd3x's uasm (pkg/uasm); generator is a scratch
// helper outside the tree.
var DecryptN3GPayloadBulk8 = mustDecode(
	"XOCf5T7/L+EAQKDjCNBN4gBQoOMAUI3lBFCN5UQAn+UEAIDgQBCg4wEgoOMAMKDjNOCf5T7/L+EI" +
		"0I3iQECE4ihQn+UFAFTh7///GhQAn+VAEKDjGCCf5TL/L+EU4J/lHv8v4RgEACAgggIiBB8AIAAC" +
		"AABAqgAg1EgAIA==")

func init() {
	if len(DecryptN3GPayloadBulk8) != 124 {
		panic(fmt.Sprintf("device: DecryptN3GPayloadBulk8 is %d bytes, want 124",
			len(DecryptN3GPayloadBulk8)))
	}
}

// ErrBulkUnreadable: the iPod answered every DFU_UPLOAD with slot 0, whatever
// its block number, so slots 1..7 of a bulk call can't be read back. Seen on
// an iPod classic 2009 (2.0.4): only every 8th block came out right. The
// caller goes on one block at a time (DecryptBlockRange); nothing of the
// group that showed it was written.
var ErrBulkUnreadable = errors.New("this iPod returns only the first slot of a bulk decrypt")

// bulkUnreadable: an iPod showed ErrBulkUnreadable in this process; later
// decrypts go one block at a time from the start.
var bulkUnreadable atomic.Bool

// Bulk decrypt tuning.
const (
	BulkN        = 8    // ciphertext slots per CallPayload call
	bulkSlotSize = 0x40 // bytes per slot
	bulkDataLen  = BulkN * bulkSlotSize
	bulkPlainPer = 0x30 // yielded plaintext per slot
)

// bulkEnabled is true unless WHEELHOUSE_DECRYPT_SAFE=1 or
// WHEELHOUSE_DECRYPT_BULK=0. Set WHEELHOUSE_DECRYPT_BULK=0 to force the
// one-block path explicitly.
func bulkEnabled() bool {
	if bulkUnreadable.Load() {
		return false
	}
	if os.Getenv("WHEELHOUSE_DECRYPT_SAFE") == "1" {
		return false
	}
	if v := os.Getenv("WHEELHOUSE_DECRYPT_BULK"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n == 0 {
			return false
		}
	}
	return true
}

// DecryptBytesResumeBulk decrypts `ciphertext` 8 × 0x30-byte chunks per
// CallPayload call via DecryptN3GPayloadBulk8, streaming plaintext to w. Same
// semantics as DecryptBytesResume (resume at startChunk, progress in
// [0, 1]) just in bigger batches. Returns an error on repeated USB
// failures; retries up to 10 times per bulk with a 25 ms backoff.
func DecryptBytesResumeBulk(ct ControlTransferer, ciphertext []byte,
	w interface{ Write([]byte) (int, error) }, startChunk int,
	progress func(float64)) error {
	total := len(ciphertext)
	totalChunks := (total + 0x2F) / 0x30
	if startChunk < 0 || startChunk > totalChunks {
		return fmt.Errorf("bulk decrypt: startChunk %d out of range [0, %d]",
			startChunk, totalChunks)
	}

	// One DFUClean up-front — after EnsureHaxedDFU the device sits in
	// whatever state the haxdfu trigger left it in, which isn't
	// guaranteed to accept a fresh DNLOAD. Mirrors wind3x.py's
	// convention at the top of its decrypt flow.
	if err := DFUClean(ct); err != nil {
		return fmt.Errorf("bulk decrypt: initial clean: %w", err)
	}

	for chunk := startChunk; chunk < totalChunks; chunk += BulkN {
		count := BulkN
		if chunk+BulkN > totalChunks {
			count = totalChunks - chunk
		}

		// Build the N × 0x40 input buffer. Every slot uses the same
		// layout: chain_seed (0x10) || ctext (0x30). For chunk 0 the
		// chain seed is zeros; for every other chunk it's the last
		// 0x10 ciphertext bytes just before that chunk's 0x30.
		//
		// Padding slots (j = count..N-1) stay all-zero. The device
		// decrypts them anyway; we drop their plaintext.
		buf := make([]byte, bulkDataLen)
		for j := 0; j < count; j++ {
			global := chunk + j
			slot := buf[j*bulkSlotSize : (j+1)*bulkSlotSize]

			if global > 0 {
				seedStart := global*0x30 - 0x10
				seedEnd := global * 0x30
				if seedEnd > total {
					seedEnd = total
				}
				if seedStart < total {
					copy(slot[:0x10], ciphertext[seedStart:seedEnd])
				}
			}
			ctStart := global * 0x30
			ctEnd := ctStart + 0x30
			if ctEnd > total {
				ctEnd = total
			}
			if ctStart < total {
				copy(slot[0x10:0x40], ciphertext[ctStart:ctEnd])
			}
		}

		var res []byte
		var lastErr error
		for tries := 0; tries < 10; tries++ {
			// On any retry, do a full DFUClean first — the bluewheel
			// ec1f24a observation applies to the bulk path too. We
			// observed a LIBUSB_ERROR_PIPE on DNLOAD after ~6000
			// successful bulks; a fresh clean recovers it.
			if tries > 0 {
				_ = DFUClean(ct)
				time.Sleep(50 * time.Millisecond)
			}
			r, err := callBulkPayload(ct, buf)
			if err == nil {
				res = r
				break
			}
			lastErr = err
		}
		if res == nil {
			return fmt.Errorf("bulk decrypt chunk %d: out of retries: %w",
				chunk, lastErr)
		}
		if len(res) < bulkDataLen {
			return fmt.Errorf("bulk decrypt chunk %d: short response (%d < %d)",
				chunk, len(res), bulkDataLen)
		}
		// Each slot decrypts a different block, so two equal slots mean the
		// iPod handed back slot 0 for slot 1: its uploads ignore the block
		// number.
		if count > 1 && bytes.Equal(res[:bulkSlotSize], res[bulkSlotSize:2*bulkSlotSize]) {
			bulkUnreadable.Store(true)
			return fmt.Errorf("bulk decrypt chunk %d: %w", chunk, ErrBulkUnreadable)
		}

		// Extract count × 0x30 plaintext from count × 0x40 result.
		// Each slot: skip the first 0x10 (chain-seed decrypt = garbage
		// for chunk 0, or the real CBC chain for later chunks that
		// XORs the plaintext away in the first block decrypt — either
		// way discarded).
		for j := 0; j < count; j++ {
			plain := res[j*bulkSlotSize+0x10 : (j+1)*bulkSlotSize]
			if _, werr := w.Write(plain); werr != nil {
				return fmt.Errorf("bulk decrypt: write at chunk %d: %w",
					chunk+j, werr)
			}
		}

		if progress != nil {
			done := chunk + count
			if done > totalChunks {
				done = totalChunks
			}
			progress(float64(done) / float64(totalChunks))
		}
		if err := checkAbort(); err != nil {
			return err // the .part keeps what is done: the next run resumes
		}
	}
	if progress != nil {
		progress(1.0)
	}
	return nil
}

// callBulkPayload runs the N=8 bulk payload once. `data` must be exactly 512
// bytes (8 × 0x40 slots prepared as `chain_seed || ctext`). Returns
// 512 bytes of in-place AES-CBC-decrypted output.
func callBulkPayload(ct ControlTransferer, data []byte) ([]byte, error) {
	if len(data) != bulkDataLen {
		return nil, fmt.Errorf("callBulkPayload: data must be %d bytes, got %d",
			bulkDataLen, len(data))
	}
	if len(data) > PrefixLen {
		return nil, fmt.Errorf("callBulkPayload: data %d > prefix %d",
			len(data), PrefixLen)
	}
	bufLen := PrefixLen + len(DecryptN3GPayloadBulk8)
	if bufLen > MaxPayloadBytes {
		return nil, fmt.Errorf("callBulkPayload: upload %d > %d", bufLen, MaxPayloadBytes)
	}
	buf := make([]byte, bufLen)
	copy(buf, data)
	for i := len(data); i < PrefixLen; i++ {
		buf[i] = 'Z'
	}
	copy(buf[PrefixLen:], DecryptN3GPayloadBulk8)

	// Pre-CallPayload DFUClean (bluewheel ec1f24a's observation).
	if err := DFUClean(ct); err != nil {
		return nil, fmt.Errorf("callBulkPayload: pre-clean: %w", err)
	}
	if err := DFUSendChunk(ct, buf, 0, DefaultTimeout); err != nil {
		return nil, fmt.Errorf("callBulkPayload: send chunk: %w", err)
	}
	if err := DFUClean(ct); err != nil {
		return nil, fmt.Errorf("callBulkPayload: clean: %w", err)
	}

	bm := SetupPacket[0]
	br := SetupPacket[1]
	wValue := uint16(SetupPacket[2]) | uint16(SetupPacket[3])<<8
	wIndex := uint16(SetupPacket[4]) | uint16(SetupPacket[5])<<8

	// Trigger with wLength = 0x40 — standard single-packet control IN
	// via HandlerFooter(DFUBufAddr, 0x40), same as the single-block
	// path. Returns the first slot (slot 0) decrypted bytes.
	slot0 := make([]byte, 0x40)
	n, err := ct.Control(bm, br, wValue, wIndex, slot0, TriggerTimeout)
	if err != nil {
		return nil, fmt.Errorf("callBulkPayload: trigger: %w", err)
	}
	if n != 0x40 {
		return nil, fmt.Errorf("callBulkPayload: trigger returned %d bytes, want 0x40", n)
	}

	// Slots 1..7 live at DFUBufAddr + i × 0x40 and are already in-place
	// decrypted. Pull them out with one DFU_UPLOAD per slot. On this
	// device the UPLOAD handler goes through the same `0x2000aa40`
	// multi-packet path that fails for sizes > 0x40 — tried
	// `UPLOAD(len=0x1C0)` adaptively and it times out identically to
	// the widened HandlerFooter. So one 0x40 UPLOAD per slot it is.
	out := make([]byte, bulkDataLen)
	copy(out[0:0x40], slot0)
	for i := uint16(1); i < BulkN; i++ {
		chunk, err := DFURecvChunk(ct, 0x40, i, DefaultTimeout)
		if err != nil {
			return nil, fmt.Errorf("callBulkPayload: upload slot %d: %w", i, err)
		}
		if len(chunk) != 0x40 {
			return nil, fmt.Errorf("callBulkPayload: slot %d returned %d bytes, want 0x40",
				i, len(chunk))
		}
		copy(out[i*0x40:(i+1)*0x40], chunk)
	}
	return out, nil
}
