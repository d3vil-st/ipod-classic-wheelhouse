// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"fmt"
	"time"
)

// The remote plugin's interface (bluewheel src/features/remote.c): vendor
// class 0xff, subclass 'B', protocol 'W', beside the disk's in the Screen
// mode of the iPod's Settings > USB Mode. internal/remote talks to it.
const (
	remoteClass, remoteSubclass, remoteProtocol = 0xff, 'B', 'W'
)

// The iPod classic's USB device in the modes of its plugins (Settings >
// USB Mode), where it is no disk: Screen Sharing (bluewheel's remote
// plugin; provisional, next to the USB DAC's) and Audio (the USB DAC).
const (
	ScreenSharingProductID uint16 = 0x1362
	USBDACProductID        uint16 = 0x1361
)

// USBDeviceMode names the plugin mode the iPod is connected in, when it is
// one of those rather than a disk: "screen" (Screen Sharing), "audio" (the
// USB DAC), or "" (neither, or no iPod). It claims nothing.
func USBDeviceMode() string {
	var on map[uint16]bool
	if productsOnBus != nil {
		on, _ = productsOnBus(ScreenSharingProductID, USBDACProductID)
	}
	if on == nil {
		ctx, err := NewUSBContext()
		if err != nil {
			return ""
		}
		on = ctx.PresentPIDs(USBVendorID, ScreenSharingProductID, USBDACProductID)
		ctx.Close()
	}
	switch {
	case on[ScreenSharingProductID]:
		return "screen"
	case on[USBDACProductID]:
		return "audio"
	}
	return ""
}

// ErrNoRemoteInterface: the iPod in disk mode has no remote interface: it
// runs no build with the remote plugin, or Settings > USB Mode is not on
// Screen (which counts from the next time the cable goes in).
var ErrNoRemoteInterface = errors.New("this iPod has no screen sharing interface: it needs the Screen " +
	"sharing plugin and Settings > USB Mode on Screen Sharing, then the cable out and in again")

// ErrRemoteNoAccess: the iPod is on the bus (in Screen Sharing, or as a
// disk) but this user can't open its USB device: no udev rule (wheelhouse
// setup-usb, or the access steps), or the Flatpak without one on the host.
var ErrRemoteNoAccess = errors.New("the iPod is connected, but this user can't open its USB device")

// RemoteDevice is the remote plugin's interface on the connected iPod,
// claimed: its two bulk endpoints (remote.Transport).
type RemoteDevice struct {
	ctx     *USBContext
	dev     *USBDevice
	In, Out uint8
}

// OpenRemote opens the remote interface of the iPod classic, waiting up to
// `wait` for the iPod to appear: in Screen Sharing it is a USB device of its
// own (05ac:1362, the interface in the disk's place); a build of bluewheel
// before that offered it beside the disk's (05ac:1261), where an iPod in
// Disk mode has none (ErrNoRemoteInterface).
func OpenRemote(wait time.Duration) (*RemoteDevice, error) {
	ctx, err := NewUSBContext()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	var dev *USBDevice
	for {
		if dev, err = ctx.OpenVIDPID(USBVendorID, ScreenSharingProductID); err == nil {
			break
		}
		if dev, err = ctx.OpenVIDPID(USBVendorID, USBMSProductID); err == nil {
			break
		}
		if time.Now().After(deadline) {
			// libusb says "no device" for any failed open: an iPod on the bus
			// that won't open is one this user may not reach.
			on := ctx.PresentPIDs(USBVendorID, ScreenSharingProductID, USBMSProductID)
			ctx.Close()
			if on[ScreenSharingProductID] || on[USBMSProductID] {
				return nil, fmt.Errorf("%w (%v)", ErrRemoteNoAccess, err)
			}
			return nil, fmt.Errorf("no iPod classic on USB (%v)", err)
		}
		time.Sleep(500 * time.Millisecond)
		ctx.Rescan()
	}
	fail := func(err error) (*RemoteDevice, error) {
		dev.Close()
		ctx.Close()
		return nil, err
	}
	iface, err := dev.FindInterface(remoteClass, remoteSubclass, remoteProtocol)
	if err != nil {
		return fail(err)
	}
	if iface < 0 {
		return fail(ErrNoRemoteInterface)
	}
	// The interface a client that just closed it held comes free a moment
	// later: a run of commands, each its own process, would find it taken.
	claimed := dev.Claim(iface)
	for until := time.Now().Add(2 * time.Second); claimed != nil && time.Now().Before(until); {
		time.Sleep(100 * time.Millisecond)
		claimed = dev.Claim(iface)
	}
	if claimed != nil {
		return fail(fmt.Errorf("the iPod's screen interface is taken (%v): is another remote client "+
			"(remote.py, another WheelHouse) using it?", claimed))
	}
	in, out, err := dev.BulkEndpoints(iface)
	if err != nil {
		return fail(err)
	}
	return &RemoteDevice{ctx: ctx, dev: dev, In: in, Out: out}, nil
}

// BulkOut and BulkIn are remote.Transport's.
func (r *RemoteDevice) BulkOut(endpoint uint8, data []byte, timeout time.Duration) (int, error) {
	return r.dev.BulkOut(endpoint, data, timeout)
}

func (r *RemoteDevice) BulkIn(endpoint uint8, length int, timeout time.Duration) ([]byte, error) {
	return r.dev.BulkIn(endpoint, length, timeout)
}

// Close releases the interface and the USB context.
func (r *RemoteDevice) Close() error {
	if r == nil {
		return nil
	}
	err := r.dev.Close()
	r.ctx.Close()
	return err
}
