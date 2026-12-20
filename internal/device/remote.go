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

// ErrNoRemoteInterface: the iPod in disk mode has no remote interface: it
// runs no build with the remote plugin, or Settings > USB Mode is not on
// Screen (which counts from the next time the cable goes in).
var ErrNoRemoteInterface = errors.New("this iPod has no screen sharing interface: it needs the Screen " +
	"sharing plugin and Settings > USB Mode on Screen Sharing, then the cable out and in again")

// RemoteDevice is the remote plugin's interface on the connected iPod,
// claimed: its two bulk endpoints (remote.Transport). The disk stays the
// system's, mounted or not.
type RemoteDevice struct {
	ctx     *USBContext
	dev     *USBDevice
	In, Out uint8
}

// OpenRemote opens the remote interface of the iPod classic connected in
// disk mode (05ac:1261), waiting up to `wait` for the iPod to appear.
func OpenRemote(wait time.Duration) (*RemoteDevice, error) {
	ctx, err := NewUSBContext()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	var dev *USBDevice
	for {
		if dev, err = ctx.OpenVIDPID(USBVendorID, USBMSProductID); err == nil {
			break
		}
		if time.Now().After(deadline) {
			ctx.Close()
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
	if err := dev.Claim(iface); err != nil {
		return fail(fmt.Errorf("the iPod's screen interface is taken (%v): is another remote client "+
			"(remote.py, another WheelHouse) using it?", err))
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
