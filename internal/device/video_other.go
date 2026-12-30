// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows && !darwin

package device

import (
	"errors"
)

// ErrVideoNotHere: restoring an iPod with video's firmware partition is
// Linux-only so far.
var ErrVideoNotHere = errors.New("restoring an iPod with video is supported on Linux only so far")

// VideoDisk is an iPod with video attached to the system as a disk.
type VideoDisk struct {
	Name, Node, Serial string
	SectorSize         int
	DiskBytes          int64
}

// VideoChecksStart: nothing can be read here.
const VideoChecksStart = false

// FindVideoDisks is Linux-only.
func FindVideoDisks() ([]VideoDisk, error) { return nil, ErrVideoNotHere }

// OpenVideoDisk is Linux-only.
func OpenVideoDisk(string) (VideoDisk, error) { return VideoDisk{}, ErrVideoNotHere }

// SysInfo is Linux-only.
func (VideoDisk) SysInfo() (DeviceInfo, error) { return DeviceInfo{}, ErrVideoNotHere }

// FirmwarePartition is Linux-only.
func (VideoDisk) FirmwarePartition() (string, FirmwarePartitionLocation, error) {
	return "", FirmwarePartitionLocation{}, ErrVideoNotHere
}

// Mounted is Linux-only.
func (VideoDisk) Mounted() ([]string, error) { return nil, ErrVideoNotHere }

// ReadPartition is Linux-only.
func ReadPartition(string, int64) ([]byte, error) { return nil, ErrVideoNotHere }

// WriteSectors is Linux-only.
func WriteSectors(string, []byte, []int, int, func(float64)) error { return ErrVideoNotHere }

// VideoAccess is how this process reaches an iPod with video's disk
// (Linux-only: here nothing does).
type VideoAccess struct {
	Unmount        func(disk string) error
	UnmountToWrite func(disk string) error
	UserUnmounts   bool
	PowerOff       func(disk string) error
}

// CurrentVideoAccess: none here.
func CurrentVideoAccess() VideoAccess { return VideoAccess{} }

// UseUDisksForVideo is Linux-only: a no-op here.
func UseUDisksForVideo() {}
