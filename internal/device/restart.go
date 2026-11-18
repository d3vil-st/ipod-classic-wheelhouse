// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"encoding/binary"
	"errors"
	"time"
)

// ResetN3GPayload restarts the iPod through its watchdog: it writes
// 0x100000 to WDTCON (0x3C800000 on the S5L8702), which resets the chip at
// once, as Rockbox's reboot and freeboot's installer do. Run through the
// recovery-entry exploit (CallPayload), it takes an iPod in DFU (plain or
// haxed) back to a normal boot, with no buttons.
var ResetN3GPayload = func() []byte {
	words := []uint32{
		0xe59f0008, // ldr r0, [pc, #8]   @ WDTCON
		0xe59f1008, // ldr r1, [pc, #8]   @ 0x100000
		0xe5801000, // str r1, [r0]       @ the watchdog resets the chip
		0xeafffffe, // b .
		0x3c800000, // WDTCON
		0x00100000,
	}
	b := make([]byte, 4*len(words))
	for i, w := range words {
		binary.LittleEndian.PutUint32(b[4*i:], w)
	}
	return b
}()

// RestartFromDFU resets an iPod in DFU so that it boots normally (into
// its firmware), instead of asking the user to hold Menu+Select. It
// returns nil once the iPod has left DFU; the connection is then gone,
// so close the Device. An error means the iPod is still in DFU (the
// caller asks the user to restart it).
func (d *Device) RestartFromDFU() error {
	if d == nil || d.dev == nil {
		return errors.New("device.RestartFromDFU: device closed")
	}
	return restartFromDFU(d.dev, func() bool { _, dfu := Present(); return dfu }, 5*time.Second)
}

// restartFromDFU runs the reset payload over ct and waits up to wait for
// inDFU to turn false.
func restartFromDFU(ct ControlTransferer, inDFU func() bool, wait time.Duration) error {
	// The iPod resets while the trigger transfer is in flight, so that
	// transfer normally fails: what counts is the iPod leaving DFU.
	_, _ = CallPayload(ct, ResetN3GPayload, nil)
	deadline := time.Now().Add(wait)
	for {
		if !inDFU() {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the iPod is still in DFU mode after the reset")
		}
		if err := sleep(200 * time.Millisecond); err != nil {
			return err
		}
	}
}
