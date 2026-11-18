// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"fmt"
	"time"
)

// CallPayload uploads `data + Z-pad + payload` to the DFU buffer and triggers
// it. Returns the 0x40-byte result the payload wrote back via its
// HandlerFooter. Faithful port of upstream wInd3x CallPayload flow for Nano3G
// (no trampoline).
//
// Pre-conditions: the device is in haxed-DFU state (or we're uploading
// HaxdfuN3GPayload to enter it; the first CallPayload from clean DFU is
// legitimate). The transferer owns the USB handle.
func CallPayload(ct ControlTransferer, payload, data []byte) ([]byte, error) {
	if len(data) > PrefixLen {
		return nil, fmt.Errorf("CallPayload data %d > prefix %d", len(data), PrefixLen)
	}
	buf := make([]byte, PrefixLen+len(payload))
	copy(buf, data)
	// Pad prefix with 'Z' (wInd3x's convention — any byte would work,
	// but matching upstream keeps the device-tested payload exact).
	for i := len(data); i < PrefixLen; i++ {
		buf[i] = 'Z'
	}
	copy(buf[PrefixLen:], payload)
	if len(buf) > MaxPayloadBytes {
		return nil, fmt.Errorf("CallPayload payload %d > %d", len(buf), MaxPayloadBytes)
	}

	if err := DFUSendChunk(ct, buf, 0, DefaultTimeout); err != nil {
		return nil, fmt.Errorf("CallPayload: send chunk: %w", err)
	}
	if err := DFUClean(ct); err != nil {
		return nil, fmt.Errorf("CallPayload: clean: %w", err)
	}
	if _, err := DFURecvChunk(ct, 0x40, 0, DefaultTimeout); err != nil {
		var ce *ControlTransferError
		if !errors.As(err, &ce) {
			return nil, fmt.Errorf("CallPayload: first upload: %w", err)
		}
		// Swallow; wInd3x explicitly tolerates this.
	}

	// Trigger. The 8-byte SETUP_PACKET's first 4 bytes also parse as
	// `b 0x220284a8`, jumping to the uploaded payload. The response is
	// the payload's 0x40-byte HandlerFooter output.
	bm := SetupPacket[0]
	br := SetupPacket[1]
	wValue := uint16(SetupPacket[2]) | uint16(SetupPacket[3])<<8
	wIndex := uint16(SetupPacket[4]) | uint16(SetupPacket[5])<<8
	resp := make([]byte, 0x40)
	n, err := ct.Control(bm, br, wValue, wIndex, resp, TriggerTimeout)
	if err != nil {
		return nil, fmt.Errorf("CallPayload: trigger: %w", err)
	}
	return resp[:n], nil
}

// EnsureHaxedDFU uploads HaxdfuN3GPayload if the device isn't already
// in haxed-DFU state. Idempotent: a no-op when string descriptor #2
// already reads ProductStringHaxed.
func EnsureHaxedDFU(ct ControlTransferer, force bool) error {
	if !force {
		s, err := GetStringDescriptor(ct, 2)
		if err == nil && s == ProductStringHaxed {
			return nil
		}
	}
	if err := DFUClean(ct); err != nil {
		return fmt.Errorf("haxed DFU: pre-clean: %w", err)
	}
	if _, err := CallPayload(ct, HaxdfuN3GPayload, nil); err != nil {
		return fmt.Errorf("haxed DFU: CallPayload: %w", err)
	}
	// Verify by polling the product string.
	for i := 0; i < 5; i++ {
		s, err := GetStringDescriptor(ct, 2)
		if err == nil && s == ProductStringHaxed {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("haxed DFU trigger: string descriptor did not change")
}
