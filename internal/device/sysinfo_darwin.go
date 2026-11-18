// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// On macOS the iPod's details come from its mounted volume, which stays
// mounted: iPod_Control/Device/SysInfoExtended, the plist Finder (and
// libgpod) keep there, read from the iPod itself. The SCSI pages Linux and
// Windows read directly are closed to non-root processes on macOS.

// ErrNoIPodSG means no mounted iPod volume with a SysInfoExtended was
// found (not connected, not mounted, or never synced).
var ErrNoIPodSG = errors.New("no mounted iPod volume with iPod_Control/Device/SysInfoExtended")

// volumesDir is where macOS mounts volumes (tests point it elsewhere).
var volumesDir = "/Volumes"

func sysInfoPath(volume string) string {
	return filepath.Join(volume, "iPod_Control", "Device", "SysInfoExtended")
}

// FindIPodSG returns the mount point of a connected iPod's volume (the
// first, when there are several: callers refuse more than one iPod first).
func FindIPodSG() (string, error) {
	if vols := FindIPodSGs(); len(vols) > 0 {
		return vols[0], nil
	}
	return "", ErrNoIPodSG
}

// FindIPodSGs lists the mount points of every connected iPod's volume.
func FindIPodSGs() []string {
	vols, _ := filepath.Glob(filepath.Join(volumesDir, "*"))
	var out []string
	for _, v := range vols {
		if _, err := os.Stat(sysInfoPath(v)); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// ReadSysInfoSG reads the iPod's details from its volume (from FindIPodSG).
// DiskBytes is the volume's size.
func ReadSysInfoSG(volume string) (DeviceInfo, []byte, error) {
	raw, err := os.ReadFile(sysInfoPath(volume))
	if err != nil {
		return DeviceInfo{}, nil, err
	}
	info := ParseSysInfo(raw)
	var st syscall.Statfs_t
	if syscall.Statfs(volume, &st) == nil {
		info.DiskBytes = int64(st.Blocks) * int64(st.Bsize)
	}
	return info, raw, nil
}
