// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !(linux || windows || darwin) || !cgo

package device

import (
	"errors"
	"runtime"
	"time"
)

// USBContext / USBDevice stubs — wheelhouse's device layer currently
// only has a working libusb binding on Linux + cgo. macOS and Windows
// come later; non-cgo cross-builds
// get the same "not implemented here" error so `go build` still works.
type USBContext struct{}
type USBDevice struct{}

var errNoUSB = errors.New("USB: libusb binding not built on " + runtime.GOOS +
	" (needs cgo + libusb-1.0; Linux, Windows and macOS only)")

// LibusbErrPipe mirrors the Linux build-tag file; the stub never returns
// it, but the constant is still referenced by MassStorage so the
// package compiles everywhere.
const LibusbErrPipe = -9

func NewUSBContext() (*USBContext, error)                  { return nil, errNoUSB }
func (c *USBContext) Close() error                         { return nil }
func (c *USBContext) Rescan() error                        { return errNoUSB }
func (c *USBContext) OpenVIDPID(uint16, uint16) (*USBDevice, error) { return nil, errNoUSB }
func (c *USBContext) PresentPIDs(uint16, ...uint16) map[uint16]bool { return nil }
func (c *USBContext) ListIPods() []AttachedIPod                      { return nil }
func (c *USBContext) OpenAt(uint16, uint16, string) (*USBDevice, error) { return nil, errNoUSB }

func (d *USBDevice) Serial() string { return "" }
func (d *USBDevice) Port() string   { return "" }

func (d *USBDevice) Claim(int) error { return errNoUSB }
func (d *USBDevice) Close() error    { return nil }
func (d *USBDevice) Via() string     { return "" }
func (d *USBDevice) Location() (int, int, bool) { return 0, 0, false }
func (d *USBDevice) EnumeratedAgo() (time.Duration, bool) { return 0, false }
func (d *USBDevice) Control(uint8, uint8, uint16, uint16, []byte, time.Duration) (int, error) {
	return 0, &ControlTransferError{Err: errNoUSB}
}
func (d *USBDevice) BulkOut(uint8, []byte, time.Duration) (int, error) {
	return 0, &ControlTransferError{Err: errNoUSB}
}
func (d *USBDevice) BulkIn(uint8, int, time.Duration) ([]byte, error) {
	return nil, &ControlTransferError{Err: errNoUSB}
}
func (d *USBDevice) ClearHalt(uint8) error                        { return errNoUSB }
func (d *USBDevice) BulkEndpoints(int) (uint8, uint8, error)      { return 0, 0, errNoUSB }
func (d *USBDevice) FindInterface(uint8, uint8, uint8) (int, error) { return -1, errNoUSB }
