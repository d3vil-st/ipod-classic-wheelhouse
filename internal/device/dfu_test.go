// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"
)

// fakeCT is a scripted ControlTransferer: each call pops the next entry
// off `scripts` and executes it. For IN transfers the script's reply
// bytes are copied into the caller's data slice; for OUT, the sent
// bytes are recorded. `script.err`, if non-nil, is returned to the
// caller.
//
// Tests verify behaviour by inspecting fakeCT.calls after the run.
type fakeCT struct {
	t      *testing.T
	calls  []ctCall
	script []scriptStep
	ix     int
}

type ctCall struct {
	bmRequestType, bRequest uint8
	wValue, wIndex          uint16
	dataLen                 int // for OUT, the length of what the caller sent (data is in Payload)
	payload                 []byte
	timeout                 time.Duration
}

type scriptStep struct {
	// reply is copied into the caller's `data` slice on an IN transfer,
	// truncated if shorter, and returned as the byte count.
	reply []byte
	err   error
}

func (f *fakeCT) Control(bmRequestType, bRequest uint8, wValue, wIndex uint16,
	data []byte, timeout time.Duration) (int, error) {
	f.t.Helper()
	call := ctCall{
		bmRequestType: bmRequestType,
		bRequest:      bRequest,
		wValue:        wValue,
		wIndex:        wIndex,
		timeout:       timeout,
	}
	if bmRequestType&0x80 == 0 {
		// OUT: record what we were asked to send.
		call.dataLen = len(data)
		call.payload = append([]byte(nil), data...)
	}
	f.calls = append(f.calls, call)

	if f.ix >= len(f.script) {
		f.t.Fatalf("fakeCT: unexpected call #%d (bm=%#x br=%#x)",
			len(f.calls), bmRequestType, bRequest)
	}
	step := f.script[f.ix]
	f.ix++
	if step.err != nil {
		return 0, step.err
	}
	if bmRequestType&0x80 != 0 {
		n := copy(data, step.reply)
		return n, nil
	}
	return len(data), nil
}

// usbErr is a sample ControlTransferError so CallPayload can tolerate it on
// the discarded first UPLOAD.
func usbErr(msg string) error {
	return &ControlTransferError{Err: errors.New(msg)}
}

// ----------------------------- tests -----------------------------

func TestCallPayloadSendsTheRightControlTransfers(t *testing.T) {
	fake := &fakeCT{
		t: t,
		script: []scriptStep{
			{},                                       // DNLOAD (block 0): OUT, ignored reply
			{},                                       // ClrStatus: OUT
			{reply: []byte{DFUStateIdle}},            // GetState: IN, returns idle
			{reply: bytes.Repeat([]byte{0xAA}, 0x40)}, // first UPLOAD: IN, 0x40 bytes
			{reply: bytes.Repeat([]byte{0xBB}, 0x40)}, // trigger: IN, 0x40 bytes
		},
	}

	got, err := CallPayload(fake, HaxdfuN3GPayload, nil)
	if err != nil {
		t.Fatalf("CallPayload: %v", err)
	}
	if n := len(fake.calls); n != 5 {
		t.Fatalf("CallPayload made %d control transfers; want 5", n)
	}

	// Call 0 — DNLOAD block 0, PrefixLen zero-prefix padded with 'Z' plus
	// the 304-byte haxdfu payload (total 0x400 = MaxPayloadBytes).
	c := fake.calls[0]
	if c.bmRequestType != bmRequestClassOut || c.bRequest != DFUDnload {
		t.Errorf("call 0 is not DNLOAD (bm=%#x br=%#x)", c.bmRequestType, c.bRequest)
	}
	if c.wValue != 0 || c.wIndex != 0 {
		t.Errorf("call 0 wValue/wIndex = %#x/%#x; want 0/0", c.wValue, c.wIndex)
	}
	if c.dataLen != PrefixLen+len(HaxdfuN3GPayload) {
		t.Errorf("DNLOAD data = %d bytes; want %d", c.dataLen, PrefixLen+len(HaxdfuN3GPayload))
	}
	for i := 0; i < PrefixLen; i++ {
		if c.payload[i] != 'Z' {
			t.Fatalf("DNLOAD prefix byte %d = %#x; want 'Z'", i, c.payload[i])
		}
	}
	if !bytes.Equal(c.payload[PrefixLen:], HaxdfuN3GPayload) {
		t.Fatal("DNLOAD payload tail != HaxdfuN3GPayload")
	}

	// Calls 1 & 2 — DFUClean (ClrStatus + GetState).
	if fake.calls[1].bRequest != DFUClrStatus {
		t.Errorf("call 1 is not CLRSTATUS")
	}
	if fake.calls[2].bRequest != DFUGetState {
		t.Errorf("call 2 is not GETSTATE")
	}

	// Call 3 — the swallowed first UPLOAD(block 0, 0x40).
	if fake.calls[3].bRequest != DFUUpload {
		t.Errorf("call 3 is not UPLOAD")
	}

	// Call 4 — the trigger. Match the SETUP_PACKET layout.
	tc := fake.calls[4]
	wantW := uint16(SetupPacket[2]) | uint16(SetupPacket[3])<<8
	wantI := uint16(SetupPacket[4]) | uint16(SetupPacket[5])<<8
	if tc.bmRequestType != SetupPacket[0] || tc.bRequest != SetupPacket[1] ||
		tc.wValue != wantW || tc.wIndex != wantI {
		t.Errorf("trigger transfer = (%#x %#x %#x %#x); want (%#x %#x %#x %#x)",
			tc.bmRequestType, tc.bRequest, tc.wValue, tc.wIndex,
			SetupPacket[0], SetupPacket[1], wantW, wantI)
	}
	if tc.timeout != TriggerTimeout {
		t.Errorf("trigger timeout = %s; want %s", tc.timeout, TriggerTimeout)
	}
	if !bytes.Equal(got, bytes.Repeat([]byte{0xBB}, 0x40)) {
		t.Fatalf("CallPayload returned %x; want 0x40 BB bytes", got[:min(len(got), 8)])
	}
}

func TestCallPayloadSwallowsFirstUploadError(t *testing.T) {
	// Some devices time out the throwaway UPLOAD; wInd3x explicitly ignores
	// the error. Make sure the trigger still goes through.
	fake := &fakeCT{
		t: t,
		script: []scriptStep{
			{},
			{},
			{reply: []byte{DFUStateIdle}},
			{err: usbErr("timed out")},                // UPLOAD fails
			{reply: bytes.Repeat([]byte{0xCC}, 0x40)}, // trigger still runs
		},
	}
	if _, err := CallPayload(fake, HaxdfuN3GPayload, nil); err != nil {
		t.Fatalf("CallPayload: %v", err)
	}
	if n := len(fake.calls); n != 5 {
		t.Fatalf("made %d calls; want 5 (trigger must still run after UPLOAD fail)", n)
	}
}

func TestCallPayloadRejectsOversizedPrefix(t *testing.T) {
	if _, err := CallPayload(&fakeCT{t: t}, HaxdfuN3GPayload, make([]byte, PrefixLen+1)); err == nil {
		t.Fatalf("CallPayload accepted an oversized data prefix")
	}
}

func TestEnsureHaxedDFUNoopWhenAlreadyHaxed(t *testing.T) {
	// String descriptor read reports "haxed dfu" → CallPayload is skipped.
	fake := &fakeCT{
		t: t,
		script: []scriptStep{
			{reply: haxedStringDescriptor()},
		},
	}
	if err := EnsureHaxedDFU(fake, false); err != nil {
		t.Fatalf("EnsureHaxedDFU: %v", err)
	}
	if n := len(fake.calls); n != 1 {
		t.Fatalf("made %d calls; want 1 (idempotent skip)", n)
	}
	if fake.calls[0].bRequest != 6 || fake.calls[0].bmRequestType != bmRequestStdIn {
		t.Errorf("first call is not GET_DESCRIPTOR")
	}
}

func TestEnsureHaxedDFURunsPayloadThenVerifies(t *testing.T) {
	// Device reports a non-haxed string first, then haxed after CallPayload.
	other := utf16StringDescriptor("iPod")
	haxed := haxedStringDescriptor()
	fake := &fakeCT{
		t: t,
		script: []scriptStep{
			{reply: other},                            // initial check
			{}, {reply: []byte{DFUStateIdle}},         // pre-clean
			{},                                        // DNLOAD
			{}, {reply: []byte{DFUStateIdle}},         // post-DNLOAD clean
			{reply: bytes.Repeat([]byte{0xAA}, 0x40)}, // first UPLOAD
			{reply: bytes.Repeat([]byte{0xBB}, 0x40)}, // trigger
			{reply: haxed},                            // verify poll — succeeds
		},
	}
	if err := EnsureHaxedDFU(fake, false); err != nil {
		t.Fatalf("EnsureHaxedDFU: %v", err)
	}
	if n := len(fake.calls); n != 9 {
		t.Fatalf("made %d calls; want 9", n)
	}
}

func TestDecryptBytesChainsBlocksCorrectly(t *testing.T) {
	// Feed 0x60 bytes of ciphertext (two 0x30 blocks). Each decrypt is
	// one DFUClean (2 calls) + one CallPayload (5 calls) = 7 calls. Two blocks
	// = 14 calls total.
	ct := bytes.Repeat([]byte{0x11}, 0x30)                 // block 0 of ciphertext
	ct = append(ct, bytes.Repeat([]byte{0x22}, 0x30)...)   // block 1
	fake := &fakeCT{t: t}
	// Scripted reply for every CallPayload. Fast path (no pre-CallPayload DFUClean):
	//   DNLOAD (OUT), in-CallPayload ClrStatus (OUT), in-CallPayload GetState (IN),
	//   swallowed UPLOAD (IN), trigger (IN).
	// 5 transfers per CallPayload instead of the old 7.
	resp0 := bytes.Repeat([]byte{0xAA}, 0x40)
	resp1 := bytes.Repeat([]byte{0xBB}, 0x40)
	addCallPayload := func(resp []byte) {
		fake.script = append(fake.script,
			scriptStep{},                                          // DNLOAD
			scriptStep{},                                          // in-CallPayload ClrStatus
			scriptStep{reply: []byte{DFUStateIdle}},               // in-CallPayload GetState
			scriptStep{reply: bytes.Repeat([]byte{0xEE}, 0x40)},   // first UPLOAD (swallowed)
			scriptStep{reply: resp},                               // trigger
		)
	}
	addCallPayload(resp0)
	addCallPayload(resp1)

	out, err := DecryptBytes(fake, ct, nil)
	if err != nil {
		t.Fatalf("DecryptBytes: %v", err)
	}
	if n := len(fake.calls); n != 10 {
		t.Fatalf("made %d calls; want 10 (2 blocks × 5 transfers, fast path)", n)
	}
	// Output: first block takes 0x30 of resp0, second takes 0x30 from
	// resp1[0x10:0x40]. Both are constant-byte fills, so just check.
	if len(out) != 0x60 {
		t.Fatalf("output len %d; want 0x60", len(out))
	}
	if !bytes.Equal(out[:0x30], bytes.Repeat([]byte{0xAA}, 0x30)) {
		t.Errorf("block 0 output: %x", out[:0x30])
	}
	if !bytes.Equal(out[0x30:], bytes.Repeat([]byte{0xBB}, 0x30)) {
		t.Errorf("block 1 output: %x", out[0x30:])
	}

	// Block 1's DNLOAD carried the CBC chain: the first 0x10 of its
	// 0x40-byte data should match the last 0x10 of ciphertext before ix=0x30.
	// The DNLOAD for block 1 is call index 7 (0..6 is block-0, 7 starts block 1).
	// Find the second DNLOAD call.
	dnloads := 0
	var block1DNLOAD *ctCall
	for i := range fake.calls {
		c := &fake.calls[i]
		if c.bRequest == DFUDnload {
			dnloads++
			if dnloads == 2 {
				block1DNLOAD = c
				break
			}
		}
	}
	if block1DNLOAD == nil {
		t.Fatal("couldn't find block-1 DNLOAD")
	}
	// The DNLOAD payload is PrefixLen bytes of data ('Z'-padded) + decrypt payload.
	// The "data" part (first 0x40 bytes) is what the decrypt kernel reads;
	// upstream feeds data[:0x40].
	got := block1DNLOAD.payload[:0x40]
	want := make([]byte, 0x40)
	copy(want[:0x10], ct[0x20:0x30]) // last 0x10 bytes of block 0
	copy(want[0x10:], ct[0x30:0x60]) // block 1 plaintext slot
	if !bytes.Equal(got, want) {
		t.Fatalf("block 1 CBC chaining wrong:\n  got %x\n want %x", got, want)
	}
}

// helpers

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// haxedStringDescriptor returns the raw USB-level bytes GetStringDescriptor
// parses, for "haxed dfu" — same shape wInd3x's ProductString uses.
func haxedStringDescriptor() []byte {
	return utf16StringDescriptor(ProductStringHaxed)
}

func utf16StringDescriptor(s string) []byte {
	// bLength, bDescriptorType=0x03, then UTF-16 LE pairs.
	bLength := 2 + 2*len(s)
	out := make([]byte, bLength)
	out[0] = byte(bLength)
	out[1] = 0x03
	for i, r := range s {
		out[2+i*2] = byte(r)
		out[2+i*2+1] = byte(r >> 8)
	}
	// Pad to 255 so our 255-byte read sees the real length prefix.
	rest := 255 - len(out)
	if rest < 0 {
		rest = 0
	}
	out = append(out, make([]byte, rest)...)
	return out
}

// Compile-time guard: time.Duration needs to exist for the test (keeps
// the import live even if the body stops using it).
var _ = time.Duration(0)

// A tiny sanity helper mentioned for future contributors: wire a real
// libusb-backed ControlTransferer up to this interface and the existing
// tests become the contract for the cgo binding.
func ExampleControlTransferer_contract() {
	fmt.Println("len(HaxdfuN3GPayload) =", len(HaxdfuN3GPayload))
	// Output: len(HaxdfuN3GPayload) = 304
}
