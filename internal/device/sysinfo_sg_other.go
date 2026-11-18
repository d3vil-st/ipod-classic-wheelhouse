// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows && !darwin

package device

import "errors"

// ErrNoIPodSG: reading SysInfo through the OS's SCSI layer is Linux-only today.
var ErrNoIPodSG = errors.New("not supported on this system")

// FindIPodSG is Linux-only.
func FindIPodSG() (string, error) { return "", ErrNoIPodSG }

// FindIPodSGs is Linux-only.
func FindIPodSGs() []string { return nil }

// ReadSysInfoSG is Linux-only.
func ReadSysInfoSG(string) (DeviceInfo, []byte, error) { return DeviceInfo{}, nil, ErrNoIPodSG }
