// SPDX-License-Identifier: GPL-3.0-only

//go:build !linux

package device

import "errors"

// ErrVideoNotHere: restoring an iPod with video's firmware partition is
// Linux-only so far.
var ErrVideoNotHere = errors.New("restoring an iPod with video is supported on Linux only so far")

// VideoDisk is an iPod with video attached to the system as a disk.
type VideoDisk struct {
	Name, Node, Serial string
	SectorSize         int
	DiskBytes          int64
}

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
