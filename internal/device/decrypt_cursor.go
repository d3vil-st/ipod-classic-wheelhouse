// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unicode/utf16"
)

// The cursor decrypt: about 1.8 KB of osos per payload call, read back
// through a hooked DFU_UPLOAD. Measured on an iPod classic 2009 (2.0.4):
// 53 ms a batch, about 5 minutes for the osos, where one block at a time
// takes 2 hours (every DFU request that changes state costs ~10 ms there;
// a 64-byte upload 0.17 ms).
//
// The boot ROM's DFU_UPLOAD (0x20003a6c) calls a fill-in through a RAM
// pointer (the upload context's [0x1c], g+0x24, where g = *0x2203fff8)
// before it sends ctx[0] (the DFU buffer) and advances ctx[8] by the
// length; an upload with block 0 resets ctx[8]. The ROM's own fill-in
// (0x20003554) does nothing, so every upload returns the same 64 bytes —
// why the bulk decrypt reads back only slot 0 on this iPod. cursorFillIn,
// installed at 0x2203d900, copies the 64 bytes at DFU buffer + 0x10 +
// ctx[8] into the buffer first: consecutive uploads walk through memory.
//
// A batch is one 2 KB DNLOAD: [IV + span 1 (0x270)] below the payload at
// 0x288, [IV + span 2 (0x4c0)] from 0x330. cursorBatchPayload decrypts both
// spans in place (0x20001f04 with a zero IV: the 16 ciphertext bytes before
// each span make the rest plain CBC) and waits for the AES engine after
// each (0x20001d48): the ROM routine starts the engine and returns, and a
// second call reprograms it while the first still runs. Then 32 uploads
// read both spans back.
//
// Once the fill-in is in, every upload rewrites the start of the DFU
// buffer, so the calls here send, clean and trigger with no upload in
// between (CallPayload's swallowed upload would overwrite the payload's
// data), and the fill-in is taken out again before anything else runs.
//
// The payloads are assembled from tools/payloads/*.asm. They use boot ROM
// addresses checked against the ROM first (romKnown); another ROM gets
// ErrCursorUnsupported and the older paths.

var (
	cursorFillIn       = mustHex("0c2090e5083090e51c109fe5031081e0000090e5043091e4043080e4042052e2fbffffca0000a0e31eff2fe130820222")
	cursorInstallLoad  = mustHex("44e09fe53eff2fe140009fe540109fe58020a0e3043091e4043080e4042052e2fbffff1a2c009fe5000090e51c109fe5241080e514009fe54010a0e318209fe532ff2fe114e09fe51eff2fe11804002000d9032220820222f8ff032240aa0020d4480020")
	cursorBatchPayload = mustHex("78e09fe53eff2fe108d04de20050a0e300508de504508de564009fe50a1da0e30120a0e30030a0e358e09fe53eff2fe154e09fe53eff2fe10050a0e300508de504508de544009fe54d1ea0e30120a0e30030a0e32ce09fe53eff2fe128e09fe53eff2fe108d08de224009fe54010a0e320209fe532ff2fe11ce09fe51eff2fe11804002020820222041f0020481d0020508502223082022240aa0020d4480020")
	plainDFUPayload    = mustHex("60e09fe53eff2fe15c409fe5004094e558509fe5240084e20510a0e11420a0e3043091e4043080e4042052e2fbffff1a141085e2170e84e20b0080e20020d1e50130d1e40130c0e4012052e2fbffff1a18009fe54010a0e314209fe532ff2fe110e09fe51eff2fe118040020f8ff03222082022240aa0020d4480020")
	peekPayload        = mustHex("1ce09fe53eff2fe118009fe5000090e54010a0e310209fe532ff2fe10ce09fe51eff2fe1180400202082022240aa0020d4480020")
	pokePayload        = mustHex("24e09fe53eff2fe120109fe5000091e5042091e5002080e54010a0e310209fe532ff2fe10ce09fe51eff2fe1180400202082022240aa0020d4480020")
)

// The boot ROM as the payloads use it: the SHA-256 of the 64 bytes at each
// of these addresses (the AES routine, the AES wait, the upload fill-in) in
// the ROM of an iPod classic 2009 (wInd3x's dump). Only the hashes are
// kept: no Apple bytes in the source.
var romKnown = []struct {
	addr uint32
	sum  [sha256.Size]byte
}{
	{0x20001c40, mustSum("73fd83b2ccdb0c3993f65773bb6617a36b2cf9c4f350a8902d7f335a79d0d086")},
	{0x20001d40, mustSum("1762428ef2155e390d9189a44c8b1ed80c0d4de9931dacb6c4490dc3cb0b6e23")},
	{0x20003540, mustSum("fc80344063acef815dc7dd18af141c00054a706ba35fc162b7b257119e76e7d3")},
}

const romKnownLen = 0x40 // bytes hashed at each romKnown address

const (
	gPointer          = 0x2203fff8 // holds g, the boot ROM's USB state
	cursorAt          = 0x2203d900 // the fill-in (after the exploit's handler at 0x2203d800)
	gUploadFillIn     = 0x24       // g+0x24: the upload context's fill-in
	romUploadFillIn   = 0x20003554 // the ROM's own: does nothing
	romDownloadDone   = 0x200034f0 // g+0x28 before the exploit puts its handler there
	gString2          = 0x17b      // g+0x17b: string descriptor 2
	cursorSpan1       = 0x270      // span 1 ciphertext, after its IV at 0
	cursorSpan2At     = 0x330      // span 2's IV; its ciphertext follows
	cursorSpan2       = 0x4c0      // span 2 ciphertext
	cursorBatchBytes  = cursorSpan1 + cursorSpan2
	cursorDownloadLen = 0x800
)

// ErrCursorUnsupported: this iPod's boot ROM isn't the one the cursor
// payloads were written for, or the cursor didn't read back what the
// payload decrypted. The decrypt goes on the older way.
var ErrCursorUnsupported = errors.New("the fast decrypt doesn't work on this iPod")

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func mustSum(s string) (sum [sha256.Size]byte) {
	b := mustHex(s)
	if len(b) != sha256.Size {
		panic("mustSum: not a SHA-256: " + s)
	}
	copy(sum[:], b)
	return sum
}

func cursorEnabled() bool {
	return os.Getenv("WHEELHOUSE_DECRYPT_CURSOR") != "0" && os.Getenv("WHEELHOUSE_DECRYPT_SAFE") != "1"
}

// callNoUpload is CallPayload without the upload between the DNLOAD and the
// trigger: send, clean, trigger.
func callNoUpload(ct ControlTransferer, payload, data []byte, size int) ([]byte, error) {
	if size < PrefixLen+len(payload) {
		size = PrefixLen + len(payload)
	}
	buf := make([]byte, size)
	copy(buf, data)
	copy(buf[PrefixLen:], payload)
	if err := DFUSendChunk(ct, buf, 0, DefaultTimeout); err != nil {
		return nil, fmt.Errorf("send: %w", err)
	}
	if err := DFUClean(ct); err != nil {
		return nil, fmt.Errorf("clean: %w", err)
	}
	return trigger(ct)
}

// cursorTriggerTimeout: a batch decrypts 1.8 KB and waits for the AES
// engine twice before it answers, longer than TriggerTimeout (50 ms, the
// one-block payload's). Cut short, every batch ran twice and some failed.
const cursorTriggerTimeout = 2 * time.Second

func trigger(ct ControlTransferer) ([]byte, error) {
	r := make([]byte, 0x40)
	n, err := ct.Control(SetupPacket[0], SetupPacket[1],
		uint16(SetupPacket[2])|uint16(SetupPacket[3])<<8,
		uint16(SetupPacket[4])|uint16(SetupPacket[5])<<8, r, cursorTriggerTimeout)
	if err != nil {
		return nil, fmt.Errorf("trigger: %w", err)
	}
	return r[:n], nil
}

// callSettled runs callNoUpload from an idle device, a few tries.
func callSettled(ct ControlTransferer, payload, data []byte, size int) ([]byte, error) {
	var last error
	for try := 0; try < 4; try++ {
		if err := dfuSettle(ct); err != nil {
			last = err
			time.Sleep(20 * time.Millisecond)
			continue
		}
		r, err := callNoUpload(ct, payload, data, size)
		if err == nil {
			return r, nil
		}
		last = err
	}
	return nil, last
}

// peek reads 64 bytes of the iPod's memory (haxed or plain DFU).
func peek(ct ControlTransferer, addr uint32) ([]byte, error) {
	data := binary.LittleEndian.AppendUint32(nil, addr)
	r, err := callSettled(ct, peekPayload, data, 0)
	if err == nil && len(r) < 0x40 {
		err = fmt.Errorf("peek %#x: %d bytes", addr, len(r))
	}
	return r, err
}

// poke writes one word of the iPod's memory.
func poke(ct ControlTransferer, addr, value uint32) error {
	data := binary.LittleEndian.AppendUint32(nil, addr)
	data = binary.LittleEndian.AppendUint32(data, value)
	_, err := callSettled(ct, pokePayload, data, 0)
	return err
}

// checkROM compares the boot ROM with what the payloads were written for.
func checkROM(ct ControlTransferer) error {
	for _, r := range romKnown {
		got, err := peek(ct, r.addr)
		if err != nil {
			return fmt.Errorf("%w: reading the boot ROM: %v", ErrCursorUnsupported, err)
		}
		if sha256.Sum256(got[:romKnownLen]) != r.sum {
			return fmt.Errorf("%w: its boot ROM differs at %#x", ErrCursorUnsupported, r.addr)
		}
	}
	return nil
}

// gAddr reads g, the boot ROM's USB state.
func gAddr(ct ControlTransferer) (uint32, error) {
	r, err := peek(ct, gPointer)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(r), nil
}

// installCursor checks the ROM, copies the fill-in to cursorAt and hooks
// it into the upload context. The iPod is in haxed DFU.
func installCursor(ct ControlTransferer) error {
	if err := checkROM(ct); err != nil {
		return err
	}
	data := make([]byte, 0x80)
	copy(data, cursorFillIn)
	r, err := callSettled(ct, cursorInstallLoad, data, 0)
	if err != nil {
		return fmt.Errorf("%w: installing the read-back: %v", ErrCursorUnsupported, err)
	}
	if !bytes.Equal(r[:min(len(r), len(cursorFillIn))], cursorFillIn[:min(len(r), len(cursorFillIn))]) {
		return fmt.Errorf("%w: the read-back didn't install", ErrCursorUnsupported)
	}
	return nil
}

// removeCursor puts the ROM's own upload fill-in back.
func removeCursor(ct ControlTransferer) error {
	g, err := gAddr(ct)
	if err != nil {
		return err
	}
	return poke(ct, g+gUploadFillIn, romUploadFillIn)
}

// decryptCursor decrypts ciphertext[start:] (start a multiple of 16) and
// writes the plaintext to w, batch by batch; the cursor must be installed.
// An interrupted run resumes from what w holds. As the other decrypts, it
// zero-pads the ciphertext to a whole 0x30-byte block and writes all of
// it (the osos pins are over that).
func decryptCursor(ct ControlTransferer, ciphertext []byte, w io.Writer, start int, progress func(float64)) error {
	total := (len(ciphertext) + 0x2f) / 0x30 * 0x30
	if start%16 != 0 || start < 0 || start > total {
		return fmt.Errorf("cursor decrypt: starting at %d of %d bytes: not a whole AES block", start, total)
	}
	if total != len(ciphertext) {
		padded := make([]byte, total)
		copy(padded, ciphertext)
		ciphertext = padded
	}
	for off, n := start, 0; off < total; off, n = off+cursorBatchBytes, n+1 {
		n1 := min(cursorSpan1, total-off)
		n2 := min(cursorSpan2, total-off-n1)
		buf := make([]byte, cursorDownloadLen)
		if off > 0 {
			copy(buf[0:16], ciphertext[off-16:off]) // the IV; zero for the first block
		}
		copy(buf[16:16+n1], ciphertext[off:off+n1])
		if n2 > 0 {
			copy(buf[cursorSpan2At:], ciphertext[off+n1-16:off+n1+n2])
		}
		p1, p2, err := cursorBatch(ct, buf, n1, n2)
		if err != nil {
			return fmt.Errorf("cursor decrypt at %#x: %w", off, err)
		}
		if _, err := w.Write(p1); err != nil {
			return err
		}
		if _, err := w.Write(p2); err != nil {
			return err
		}
		if progress != nil {
			progress(float64(off+n1+n2) / float64(total))
		}
		if n%32 == 31 {
			if err := checkAbort(); err != nil {
				return err // w keeps what is done: the next run resumes
			}
		}
	}
	return nil
}

// cursorBatch sends one batch (buf, the 2 KB download without the payload)
// and reads its two spans back: n1 and n2 bytes of plaintext.
func cursorBatch(ct ControlTransferer, buf []byte, n1, n2 int) ([]byte, []byte, error) {
	need := n1 // upload bytes, counted from DFU buffer + 0x10
	if n2 > 0 {
		need = cursorSpan2At + n2
	}
	var last error
	for try := 0; try < 4; try++ {
		first, err := callSettled(ct, cursorBatchPayload, buf, cursorDownloadLen)
		if err != nil {
			last = err
			continue
		}
		out := make([]byte, 0, need+0x40)
		for i := 0; len(out) < need; i++ {
			block := uint16(1)
			if i == 0 {
				block = 0 // resets the cursor
			}
			u := make([]byte, 0x40)
			got, err := ct.Control(bmRequestClassIn, DFUUpload, block, 0, u, DefaultTimeout)
			if err != nil {
				last = fmt.Errorf("upload %d: %w", i, err)
				break
			}
			if got != 0x40 {
				last = fmt.Errorf("upload %d: %d bytes", i, got)
				break
			}
			out = append(out, u...)
		}
		if len(out) < need {
			continue
		}
		// The trigger answers with the payload's own copy of the first
		// plaintext: the read-back must agree with it.
		k := min(min(len(first), n1), 0x40)
		if !bytes.Equal(first[:k], out[:k]) {
			return nil, nil, fmt.Errorf("%w: the read-back disagrees with the payload", ErrCursorUnsupported)
		}
		var p2 []byte
		if n2 > 0 {
			p2 = out[cursorSpan2At : cursorSpan2At+n2]
		}
		return out[:n1], p2, nil
	}
	return nil, nil, last
}

// RestorePlainDFU takes the iPod from haxed DFU back to Apple's plain DFU,
// in RAM, without the user: the boot ROM's download handler and upload
// fill-in (g+0x24..0x38) and string descriptor 2 ("USB DFU Device") as they
// are before the exploit. The boot ROM's own image loader then runs a DFU
// download again (Apple's recovery loader was, on an iPod classic 2009),
// so install.dfu can follow the decrypt in the same DFU session.
func (d *Device) RestorePlainDFU() error {
	if d == nil || d.dev == nil {
		return errors.New("device.RestorePlainDFU: no iPod in DFU open")
	}
	ct := d.dev
	if err := checkROM(ct); err != nil {
		return err
	}
	name := utf16.Encode([]rune("USB DFU Device"))
	desc := []byte{byte(2 + 2*len(name)), 3}
	for _, u := range name {
		desc = binary.LittleEndian.AppendUint16(desc, u)
	}
	data := make([]byte, 0x14, 0x14+len(desc))
	binary.LittleEndian.PutUint32(data[0:], romUploadFillIn)
	binary.LittleEndian.PutUint32(data[4:], romDownloadDone) // g+0x2c..0x34 stay 0
	data = append(data, desc...)
	if _, err := callSettled(ct, plainDFUPayload, data, 0); err != nil {
		return fmt.Errorf("device.RestorePlainDFU: %w", err)
	}
	if err := dfuSettle(ct); err != nil {
		return fmt.Errorf("device.RestorePlainDFU: %w", err)
	}
	if s, err := GetStringDescriptor(ct, 2); err != nil || s != "USB DFU Device" {
		return fmt.Errorf("device.RestorePlainDFU: the iPod still reads %q (%v)", s, err)
	}
	return nil
}
