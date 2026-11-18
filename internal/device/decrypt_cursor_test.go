// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"testing"
	"time"
)

// cursorFake is a haxed-DFU iPod for the cursor decrypt: it runs the
// payloads by what they are, and "decrypts" with a stand-in for AES-CBC
// (P[i] = C[i] ^ C[i-1] ^ 0x5a per 16-byte block, the block before the
// first being the IV), so the host's batching, IVs and offsets are checked
// against the same function over the whole stream.
type cursorFake struct {
	buf       [cursorDownloadLen]byte
	installed bool
	cursor    int
	badROM    bool
	pokes     map[uint32]uint32
	batches   int
}

// fakeROM stands in for the boot ROM at addr: the source keeps only the
// hashes of the real one, so the fake serves these bytes and useFakeROM
// points romKnown at their hashes for the test.
func fakeROM(addr uint32) []byte {
	b := make([]byte, romKnownLen)
	for i := range b {
		b[i] = byte(addr>>8) ^ byte(i*37)
	}
	return b
}

func useFakeROM(t *testing.T) {
	saved := romKnown
	romKnown = append(romKnown[:0:0], romKnown...)
	for i := range romKnown {
		romKnown[i].sum = sha256.Sum256(fakeROM(romKnown[i].addr))
	}
	t.Cleanup(func() { romKnown = saved })
}

func fakeCBC(c []byte, iv []byte) []byte {
	out := make([]byte, len(c))
	prev := iv
	for i := 0; i < len(c); i += 16 {
		for j := 0; j < 16; j++ {
			out[i+j] = c[i+j] ^ prev[j] ^ 0x5a
		}
		prev = c[i : i+16]
	}
	return out
}

func (f *cursorFake) Control(bm, br uint8, wValue, wIndex uint16, data []byte, _ time.Duration) (int, error) {
	switch {
	case bm == bmRequestClassOut && br == DFUDnload:
		f.buf = [cursorDownloadLen]byte{}
		copy(f.buf[:], data)
		return len(data), nil
	case bm == bmRequestClassOut:
		return 0, nil // CLRSTATUS, ABORT
	case bm == bmRequestClassIn && br == DFUGetState:
		data[0] = DFUStateIdle
		return 1, nil
	case bm == bmRequestClassIn && br == DFUUpload:
		if !f.installed {
			return copy(data, f.buf[:0x40]), nil
		}
		if wValue == 0 {
			f.cursor = 0
		}
		var src [0x40]byte
		if at := 0x10 + f.cursor; at < cursorDownloadLen {
			copy(src[:], f.buf[at:])
		}
		f.cursor += len(data)
		return copy(data, src[:]), nil
	case bm == SetupPacket[0] && br == SetupPacket[1]:
		return f.run(data)
	}
	return 0, errors.New("cursorFake: unexpected request")
}

func (f *cursorFake) run(reply []byte) (int, error) {
	payload := f.buf[PrefixLen:]
	arg := binary.LittleEndian.Uint32(f.buf[0:])
	switch {
	case bytes.HasPrefix(payload, peekPayload):
		var mem [0x40]byte
		for _, r := range romKnown {
			if r.addr == arg {
				copy(mem[:], fakeROM(arg))
				if f.badROM {
					mem[3] ^= 1
				}
			}
		}
		if arg == gPointer {
			binary.LittleEndian.PutUint32(mem[:], 0x2202653c)
		}
		return copy(reply, mem[:]), nil
	case bytes.HasPrefix(payload, cursorInstallLoad):
		f.installed = true
		return copy(reply, f.buf[:0x40]), nil
	case bytes.HasPrefix(payload, pokePayload):
		if f.pokes == nil {
			f.pokes = map[uint32]uint32{}
		}
		f.pokes[arg] = binary.LittleEndian.Uint32(f.buf[4:])
		if arg == 0x2202653c+gUploadFillIn && f.pokes[arg] == romUploadFillIn {
			f.installed = false
		}
		return copy(reply, f.buf[:0x40]), nil
	case bytes.HasPrefix(payload, cursorBatchPayload):
		f.batches++
		s1 := f.buf[0:0x280]
		copy(s1[16:], fakeCBC(s1[16:], s1[:16]))
		s2 := f.buf[cursorSpan2At:cursorDownloadLen]
		copy(s2[16:], fakeCBC(s2[16:], s2[:16]))
		return copy(reply, f.buf[0x10:0x50]), nil
	}
	return 0, errors.New("cursorFake: unknown payload")
}

func TestCursorDecrypt(t *testing.T) {
	useFakeROM(t)
	ct := make([]byte, 3*cursorBatchBytes+0x130)
	for i := range ct {
		ct[i] = byte(i*131 + i>>7)
	}
	// Its length isn't whole 0x30-byte blocks: the plaintext is the padded
	// stream's (as the other decrypts write it).
	want := fakeCBC(append(append([]byte{}, ct...), make([]byte, (0x30-len(ct)%0x30)%0x30)...), make([]byte, 16))
	for _, start := range []int{0, cursorBatchBytes + 0x40, len(ct) - 0x10} {
		f := &cursorFake{}
		if err := installCursor(f); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		var last float64
		if err := decryptCursor(f, ct, &out, start, func(p float64) { last = p }); err != nil {
			t.Fatalf("from %#x: %v", start, err)
		}
		if !bytes.Equal(out.Bytes(), want[start:]) {
			t.Fatalf("from %#x: plaintext differs", start)
		}
		if last != 1 {
			t.Fatalf("from %#x: progress ended at %v", start, last)
		}
		if err := removeCursor(f); err != nil || f.installed {
			t.Fatalf("remove: %v, installed %v", err, f.installed)
		}
	}
	// A body that isn't whole blocks is zero-padded to a 0x30-byte block,
	// as the other decrypts do.
	odd := ct[:2*cursorBatchBytes+0x18]
	padded := append(append([]byte{}, odd...), make([]byte, (0x30-len(odd)%0x30)%0x30)...)
	f := &cursorFake{}
	if err := installCursor(f); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := decryptCursor(f, odd, &out, 0, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), fakeCBC(padded, make([]byte, 16))) {
		t.Fatalf("padded body: %d bytes, differs", out.Len())
	}
	if err := decryptCursor(f, ct, &bytes.Buffer{}, 8, nil); err == nil {
		t.Fatal("a start inside an AES block was accepted")
	}
}

// TestCursorUnsupported: another boot ROM, or a read-back that disagrees
// with the payload, is ErrCursorUnsupported (the older ways go on).
func TestCursorUnsupported(t *testing.T) {
	useFakeROM(t)
	if err := installCursor(&cursorFake{badROM: true}); !errors.Is(err, ErrCursorUnsupported) {
		t.Fatalf("another ROM: %v", err)
	}
	f := &cursorFake{}
	if err := installCursor(f); err != nil {
		t.Fatal(err)
	}
	f.installed = false // uploads return the same window again
	err := decryptCursor(f, make([]byte, 2*cursorBatchBytes), &bytes.Buffer{}, cursorBatchBytes, nil)
	if !errors.Is(err, ErrCursorUnsupported) {
		t.Fatalf("read-back without the cursor: %v", err)
	}
}
