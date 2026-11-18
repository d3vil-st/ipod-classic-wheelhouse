// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package device

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// UDisks2 reaches the iPod with video's disk for an unprivileged program
// (the GUI, a Flatpak among them): the system's disk service opens its
// block devices and hands over a descriptor, unmounts its filesystems and
// powers it off, each as polkit allows the user at the seat (on a desktop:
// the open asks for the administrator password once, kept a few minutes;
// unmounting one's own mount and powering off a USB drive ask nothing).
// The descriptor is all the 5.5G's install needs: SysInfo goes through
// SG_IO on the disk (INQUIRY is allowed on a read-only descriptor), and
// the firmware partition is read and written through its own.

const (
	udisksService  = "org.freedesktop.UDisks2"
	udisksRoot     = "/org/freedesktop/UDisks2"
	udisksBlock    = "org.freedesktop.UDisks2.Block"
	udisksFS       = "org.freedesktop.UDisks2.Filesystem"
	udisksDrive    = "org.freedesktop.UDisks2.Drive"
	udisksTimeout  = 2 * time.Minute // the password dialog included
	udisksNoAccess = "org.freedesktop.UDisks2.Error.NotAuthorized"
)

// ErrUDisksDenied means the user did not allow the disk access (the
// password dialog was dismissed, or polkit refused).
var ErrUDisksDenied = errors.New("access to the iPod's disk was not allowed")

// ErrNoUDisks means the system's disk service can't be reached (no
// UDisks2, or a sandbox without access to it).
var ErrNoUDisks = errors.New("the system's disk service (UDisks2) can't be reached")

// UDisks is a connection to UDisks2 on the system bus.
type UDisks struct {
	conn *dbus.Conn
}

// ConnectUDisks connects to UDisks2.
func ConnectUDisks() (*UDisks, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoUDisks, err)
	}
	u := &UDisks{conn: conn}
	var version dbus.Variant
	err = conn.Object(udisksService, udisksRoot+"/Manager").Call("org.freedesktop.DBus.Properties.Get", 0,
		"org.freedesktop.UDisks2.Manager", "Version").Store(&version)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("%w: %v", ErrNoUDisks, err)
	}
	return u, nil
}

// Close closes the connection.
func (u *UDisks) Close() error { return u.conn.Close() }

type udisksObject struct {
	path       dbus.ObjectPath
	device     string // the Block's Device, e.g. /dev/sdb2
	drive      dbus.ObjectPath
	mounts     []string // the Filesystem's MountPoints
	filesystem bool
}

// objects lists UDisks2's block devices.
func (u *UDisks) objects() ([]udisksObject, error) {
	var managed map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	err := u.conn.Object(udisksService, udisksRoot).Call(
		"org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&managed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoUDisks, err)
	}
	cstr := func(v dbus.Variant) string {
		b, _ := v.Value().([]byte)
		return string(bytes.TrimRight(b, "\x00"))
	}
	var out []udisksObject
	for path, ifaces := range managed {
		block, ok := ifaces[udisksBlock]
		if !ok {
			continue
		}
		o := udisksObject{path: path, device: cstr(block["Device"])}
		if d, ok := block["Drive"].Value().(dbus.ObjectPath); ok {
			o.drive = d
		}
		if fs, ok := ifaces[udisksFS]; ok {
			o.filesystem = true
			if mps, ok := fs["MountPoints"].Value().([][]byte); ok {
				for _, mp := range mps {
					o.mounts = append(o.mounts, string(bytes.TrimRight(mp, "\x00")))
				}
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// object is UDisks2's block device for node.
func (u *UDisks) object(node string) (udisksObject, error) {
	objs, err := u.objects()
	if err != nil {
		return udisksObject{}, err
	}
	real, _ := filepath.EvalSymlinks(node)
	for _, o := range objs {
		if o.device == node || (real != "" && o.device == real) {
			return o, nil
		}
	}
	return udisksObject{}, fmt.Errorf("UDisks2 doesn't know %s", node)
}

// call calls a UDisks2 method that may ask for authorization.
func (u *UDisks) call(path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), udisksTimeout)
	defer cancel()
	return u.conn.Object(udisksService, path).CallWithContext(ctx, method,
		dbus.FlagAllowInteractiveAuthorization, args...)
}

func udisksErr(what string, err error) error {
	var de dbus.Error
	if errors.As(err, &de) && (de.Name == udisksNoAccess ||
		strings.HasSuffix(de.Name, ".NotAuthorizedDismissed") ||
		strings.HasSuffix(de.Name, ".NotAuthorizedCanObtain")) {
		return fmt.Errorf("%s: %w", what, ErrUDisksDenied)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// Open opens block device node (read-only, or read and write) through
// UDisks2: the descriptor it hands over, as an *os.File.
func (u *UDisks) Open(node string, write bool) (*os.File, error) {
	o, err := u.object(node)
	if err != nil {
		return nil, err
	}
	mode := "r"
	if write {
		mode = "rw"
	}
	var fd dbus.UnixFD
	opts := map[string]dbus.Variant{"flags": dbus.MakeVariant(int32(syscall.O_CLOEXEC))}
	if err := u.call(o.path, udisksBlock+".OpenDevice", mode, opts).Store(&fd); err != nil {
		return nil, udisksErr("open "+node, err)
	}
	return os.NewFile(uintptr(fd), node), nil
}

// Unmount unmounts every mounted filesystem on disk (e.g. /dev/sdb) and
// its partitions.
func (u *UDisks) Unmount(disk string) error {
	objs, err := u.objects()
	if err != nil {
		return err
	}
	name := filepath.Base(disk)
	if real, err := filepath.EvalSymlinks(disk); err == nil {
		name = filepath.Base(real)
	}
	for _, o := range objs {
		if !o.filesystem || len(o.mounts) == 0 || !onDisk(filepath.Base(o.device), name) {
			continue
		}
		if err := u.call(o.path, udisksFS+".Unmount", map[string]dbus.Variant{}).Store(); err != nil {
			return udisksErr("unmount "+o.device, err)
		}
	}
	return nil
}

// PowerOff powers off the drive of disk (what a file manager's Eject does
// to a USB disk): an iPod with video then restarts into its firmware.
func (u *UDisks) PowerOff(disk string) error {
	o, err := u.object(disk)
	if err != nil {
		return err
	}
	if o.drive == "" || o.drive == "/" {
		return fmt.Errorf("UDisks2 has no drive for %s", disk)
	}
	if err := u.call(o.drive, udisksDrive+".PowerOff", map[string]dbus.Variant{}).Store(); err != nil {
		return udisksErr("power off "+disk, err)
	}
	return nil
}
