// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

// decryptCallScript is 5 script steps per CallPayload on the fast path:
//   DNLOAD (OUT), in-CallPayload ClrStatus (OUT), in-CallPayload GetState (IN),
//   swallowed UPLOAD (IN), trigger (IN).
// A single decryptTrigger call pushes all 5.
func decryptCallScript(reply []byte) []scriptStep {
	return []scriptStep{
		{},                                        // CallPayload: DNLOAD (OUT)
		{},                                        // CallPayload DFUClean: ClrStatus (OUT)
		{reply: []byte{DFUStateIdle}},             // CallPayload DFUClean: GetState (IN)
		{reply: bytes.Repeat([]byte{0xEE}, 0x40)}, // CallPayload: first UPLOAD (swallowed) (IN)
		{reply: reply},                            // CallPayload: trigger (IN)
	}
}

// TestDecryptBytesResumeMatchesFromZero proves that starting at block 0
// and starting at some later block N (with an already-written stream
// for 0..N) produce the same final bytes, bit for bit.
func TestDecryptBytesResumeMatchesFromZero(t *testing.T) {
	// 4 blocks of ciphertext.
	ciphertext := make([]byte, 4*0x30)
	for i := range ciphertext {
		ciphertext[i] = byte(i + 1)
	}
	// Scripted plaintext replies — distinct per block so a mis-chain
	// shows up as wrong bytes.
	replies := [][]byte{
		bytes.Repeat([]byte{0xAA}, 0x40),
		bytes.Repeat([]byte{0xBB}, 0x40),
		bytes.Repeat([]byte{0xCC}, 0x40),
		bytes.Repeat([]byte{0xDD}, 0x40),
	}

	// Full decrypt (startBlock = 0).
	fake := &fakeCT{t: t}
	for _, r := range replies {
		fake.script = append(fake.script, decryptCallScript(r)...)
	}
	full, err := DecryptBytes(fake, ciphertext, nil)
	if err != nil {
		t.Fatalf("DecryptBytes(full): %v", err)
	}
	if len(full) != 4*0x30 {
		t.Fatalf("full len = %d; want %d", len(full), 4*0x30)
	}

	// Resumed decrypt: pretend we already have blocks 0 and 1 (2*0x30 bytes).
	have := append([]byte(nil), full[:2*0x30]...)
	fake2 := &fakeCT{t: t}
	// Only blocks 2 and 3 are scripted.
	for _, r := range replies[2:] {
		fake2.script = append(fake2.script, decryptCallScript(r)...)
	}
	var buf bytesBuffer
	buf.b = have
	if err := DecryptBytesResume(fake2, ciphertext, &buf, 2, nil); err != nil {
		t.Fatalf("DecryptBytesResume(startBlock=2): %v", err)
	}
	if !bytes.Equal(buf.b, full) {
		t.Fatalf("resumed output != full output:\n  resumed[%d]: %x\n     full[%d]: %x",
			len(buf.b), buf.b[:16], len(full), full[:16])
	}
}

// TestDecryptBytesResumeRejectsBadStart proves the resume check guards
// against a startBlock past the ciphertext end.
func TestDecryptBytesResumeRejectsBadStart(t *testing.T) {
	ciphertext := make([]byte, 2*0x30)
	var buf bytesBuffer
	if err := DecryptBytesResume(&fakeCT{t: t}, ciphertext, &buf, 10, nil); err == nil {
		t.Fatal("DecryptBytesResume accepted startBlock past end")
	}
}

// TestDecryptBlockRangeIsRandomAccess: decrypting blocks [1, 3) alone
// sends each block with the 0x10 ciphertext bytes before it as the IV and
// yields the same bytes a full decrypt gives for those blocks.
func TestDecryptBlockRangeIsRandomAccess(t *testing.T) {
	ciphertext := make([]byte, 4*0x30)
	for i := range ciphertext {
		ciphertext[i] = byte(i + 1)
	}
	replies := [][]byte{bytes.Repeat([]byte{0xBB}, 0x40), bytes.Repeat([]byte{0xCC}, 0x40)}
	fake := &fakeCT{t: t}
	for _, r := range replies {
		fake.script = append(fake.script, decryptCallScript(r)...)
	}
	var buf bytesBuffer
	if err := DecryptBlockRange(fake, ciphertext, &buf, 1, 3, nil); err != nil {
		t.Fatal(err)
	}
	want := append(append([]byte(nil), replies[0][0x10:]...), replies[1][0x10:]...)
	if !bytes.Equal(buf.b, want) {
		t.Fatalf("range output %x, want %x", buf.b, want)
	}
	if len(fake.calls) != 2*5 {
		t.Fatalf("%d control transfers, want 10 (2 blocks)", len(fake.calls))
	}
	for i, block := range []int{1, 2} {
		request := append(append([]byte(nil), ciphertext[block*0x30-0x10:block*0x30]...),
			ciphertext[block*0x30:block*0x30+0x30]...)
		if !bytes.Contains(fake.calls[i*5].payload, request) {
			t.Fatalf("block %d: DNLOAD does not carry IV+ciphertext %x", block, request)
		}
	}
	if err := DecryptBlockRange(fake, ciphertext, &buf, 3, 5, nil); err == nil {
		t.Fatal("range past the end accepted")
	}
}

// slot0Only answers every DFU_UPLOAD with slot 0, as the iPod classic 2009
// did; everything else succeeds.
type slot0Only struct{ uploads int }

func (s *slot0Only) Control(bm, br uint8, wValue, wIndex uint16, data []byte, _ time.Duration) (int, error) {
	switch {
	case bm == bmRequestClassIn && br == DFUGetState:
		data[0] = DFUStateIdle
	case bm == bmRequestClassIn && br == DFUUpload:
		s.uploads++
		for i := range data {
			data[i] = 0xAA // the same bytes whatever wValue says
		}
	case bm == SetupPacket[0] && br == SetupPacket[1]:
		for i := range data {
			data[i] = 0xAA // slot 0
		}
	}
	return len(data), nil
}

// TestBulkUnreadable: an iPod whose uploads ignore the block number stops
// the bulk decrypt with ErrBulkUnreadable before anything of it is
// written, and later decrypts in this process don't try bulk again.
func TestBulkUnreadable(t *testing.T) {
	t.Cleanup(func() { bulkUnreadable.Store(false) })
	var out bytes.Buffer
	err := DecryptBytesResumeBulk(&slot0Only{}, make([]byte, 0x30*BulkN*2), &out, 0, nil)
	if !errors.Is(err, ErrBulkUnreadable) || out.Len() != 0 {
		t.Fatalf("err %v, wrote %d bytes", err, out.Len())
	}
	if bulkEnabled() {
		t.Fatal("bulk still enabled")
	}
}
