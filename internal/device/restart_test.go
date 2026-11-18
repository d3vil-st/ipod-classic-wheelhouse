// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestResetN3GPayloadWritesWDTCON(t *testing.T) {
	want := []byte{
		0x08, 0x00, 0x9f, 0xe5, // ldr r0, [pc, #8]
		0x08, 0x10, 0x9f, 0xe5, // ldr r1, [pc, #8]
		0x00, 0x10, 0x80, 0xe5, // str r1, [r0]
		0xfe, 0xff, 0xff, 0xea, // b .
		0x00, 0x00, 0x80, 0x3c, // WDTCON
		0x00, 0x00, 0x10, 0x00, // 0x100000
	}
	if !bytes.Equal(ResetN3GPayload, want) {
		t.Fatalf("ResetN3GPayload = % x\nwant             % x", ResetN3GPayload, want)
	}
}

// TestRestartFromDFU: the payload goes out through CallPayload, the failed
// trigger (the iPod resetting) is not an error, and leaving DFU is.
func TestRestartFromDFU(t *testing.T) {
	fake := &fakeCT{t: t, script: []scriptStep{
		{},                            // DNLOAD
		{},                            // ClrStatus
		{reply: []byte{DFUStateIdle}}, // GetState
		{reply: make([]byte, 0x40)},   // first UPLOAD
		{err: usbErr("no device")},    // trigger: the iPod resets mid-transfer
	}}
	polls := 0
	err := restartFromDFU(fake, func() bool { polls++; return polls < 3 }, time.Second)
	if err != nil {
		t.Fatalf("restartFromDFU: %v", err)
	}
	if len(fake.calls) != 5 {
		t.Fatalf("%d control transfers, want 5", len(fake.calls))
	}
	sent := fake.calls[0].payload
	if !bytes.Equal(sent[PrefixLen:], ResetN3GPayload) {
		t.Errorf("DNLOAD carried % x after the prefix, want the reset payload", sent[PrefixLen:])
	}
}

func TestRestartFromDFUStillInDFU(t *testing.T) {
	fake := &fakeCT{t: t, script: []scriptStep{
		{}, {}, {reply: []byte{DFUStateIdle}}, {reply: make([]byte, 0x40)}, {reply: make([]byte, 0x40)},
	}}
	err := restartFromDFU(fake, func() bool { return true }, 300*time.Millisecond)
	if err == nil || errors.Is(err, ErrAborted) {
		t.Fatalf("restartFromDFU with the iPod still in DFU: %v, want an error", err)
	}
}
