// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package device

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// The iPod with video's firmware partition on Windows: the iPod stays with
// the system's USB storage driver, and its \\.\PhysicalDriveN is read and
// written directly. That takes administrator rights, which the app has
// (it runs elevated) and the command line needs (ErrNeedAdmin). Windows
// mounts only the music volume, never the firmware partition (an MBR type
// 0 partition, or an Apple Partition Map Windows doesn't read), and lets
// an administrator write a drive's sectors outside its mounted volumes, so
// the music volume stays mounted; the iPod is flushed and ejected at the
// end (a SCSI eject), which makes it leave disk mode and restart.

const (
	ioctlDiskGetDriveGeometryEx          = 0x700A0
	ioctlVolumeGetVolumeDiskExtents      = 0x560000
	ioctlStorageGetDeviceNumber          = 0x2D1080
	fileFlagNoBuffering                  = 0x20000000
	fileFlagWriteThrough                 = 0x80000000
	videoPartitionSep                    = "@" // FirmwarePartition's node: <drive>@<byte offset>
	scsiStartStopUnit               byte = 0x1B
)

// VideoChecksStart says whether this system can read which build a 5.5G
// started after an install (its SysInfo over SCSI pass-through): yes.
const VideoChecksStart = true

// ErrVideoNotHere is never returned on Windows (kept for the shared code).
var ErrVideoNotHere = errors.New("the iPod with video is not supported on this system")

// VideoDisk is an iPod with video attached to the system as a disk.
type VideoDisk struct {
	Name       string // "PhysicalDrive<N>"
	Node       string // \\.\PhysicalDrive<N>
	Serial     string // the USB serial number (the FireWire GUID)
	SectorSize int    // the logical sector size the disk reports
	DiskBytes  int64
	number     int
}

// VideoAccess is how this process reaches an iPod with video's disk: on
// Windows directly, with the eject done here.
type VideoAccess struct {
	Unmount        func(disk string) error // nil: the music volume stays mounted
	UnmountToWrite func(disk string) error // nil: the same (macOS's)
	UserUnmounts   bool                    // false: nor does the user (Linux's)
	PowerOff       func(disk string) error
}

// CurrentVideoAccess: the music volume stays mounted; the iPod is ejected
// here after the write.
func CurrentVideoAccess() VideoAccess { return VideoAccess{PowerOff: ejectVideoDrive} }

// UseUDisksForVideo is Linux-only: a no-op here.
func UseUDisksForVideo() {}

// driveDescriptor is the drive's STORAGE_DEVICE_DESCRIPTOR strings: vendor,
// product, and the serial number (the USB serial, the FireWire GUID).
func driveDescriptor(path string) (vendor, product, serial string, err error) {
	h, err := openDrive(path, 0)
	if err != nil {
		return "", "", "", err
	}
	defer syscall.CloseHandle(h)
	query := [3]uint32{0 /* StorageDeviceProperty */, 0 /* PropertyStandardQuery */, 0}
	var buf [1024]byte
	var n uint32
	if err := syscall.DeviceIoControl(h, ioctlStorageQueryProperty,
		(*byte)(unsafe.Pointer(&query[0])), uint32(unsafe.Sizeof(query)),
		&buf[0], uint32(len(buf)), &n, nil); err != nil {
		return "", "", "", err
	}
	str := func(at int) string {
		off := int(uint32(buf[at]) | uint32(buf[at+1])<<8 | uint32(buf[at+2])<<16 | uint32(buf[at+3])<<24)
		if off <= 0 || off >= int(n) {
			return ""
		}
		end := off
		for end < int(n) && buf[end] != 0 {
			end++
		}
		return strings.TrimSpace(string(buf[off:end]))
	}
	// VendorIdOffset 12, ProductIdOffset 16, SerialNumberOffset 24.
	return str(12), str(16), str(24), nil
}

// driveGeometry is the drive's logical sector size and size in bytes.
func driveGeometry(h syscall.Handle) (sector int, size int64, err error) {
	var buf [256]byte
	var n uint32
	if err := syscall.DeviceIoControl(h, ioctlDiskGetDriveGeometryEx, nil, 0,
		&buf[0], uint32(len(buf)), &n, nil); err != nil {
		return 0, 0, err
	}
	// DISK_GEOMETRY_EX: DISK_GEOMETRY (Cylinders 8, MediaType 4,
	// TracksPerCylinder 4, SectorsPerTrack 4, BytesPerSector 4), DiskSize 8.
	sector = int(*(*uint32)(unsafe.Pointer(&buf[20])))
	size = *(*int64)(unsafe.Pointer(&buf[24]))
	return sector, size, nil
}

// FindVideoDisks lists the iPods with video attached as disks. An iPod
// disk is one when its SysInfo says so (the PortalPlayer families), or,
// where SysInfo can't be read, when it reports 2048-byte sectors (the
// iPod classic's are 512).
func FindVideoDisks() ([]VideoDisk, error) {
	var out []VideoDisk
	for i := 0; i < maxPhysicalDrives; i++ {
		path := fmt.Sprintf(`\\.\PhysicalDrive%d`, i)
		vendor, product, serial, err := driveDescriptor(path)
		if err != nil || vendor != "Apple" || product != "iPod" {
			continue
		}
		d := VideoDisk{Name: fmt.Sprintf("PhysicalDrive%d", i), Node: path, Serial: serial, number: i}
		h, err := openDrive(path, syscall.GENERIC_READ)
		if err == nil {
			d.SectorSize, d.DiskBytes, _ = driveGeometry(h)
			syscall.CloseHandle(h)
		}
		if info, err := d.SysInfo(); err == nil {
			if info.Platform() != PlatformPP502x {
				continue
			}
			if d.Serial == "" {
				d.Serial = info.FireWireGUID
			}
		} else if d.SectorSize != VideoSectorStep {
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

// OpenVideoDisk returns the iPod with video at node (\\.\PhysicalDriveN),
// or the only one attached when node is "".
func OpenVideoDisk(node string) (VideoDisk, error) {
	disks, err := FindVideoDisks()
	if err != nil {
		return VideoDisk{}, err
	}
	if node != "" {
		for _, d := range disks {
			if strings.EqualFold(d.Node, node) || strings.EqualFold(d.Name, node) {
				return d, nil
			}
		}
		return VideoDisk{}, fmt.Errorf("%s is not an iPod with video (05ac:%04x) disk", node, IPodVideoProductID)
	}
	switch len(disks) {
	case 0:
		return VideoDisk{}, fmt.Errorf("no iPod with video (05ac:%04x) is attached as a disk: "+
			"connect it with its firmware running, or reset it and hold Select+Play for disk mode",
			IPodVideoProductID)
	case 1:
		return disks[0], nil
	}
	return VideoDisk{}, fmt.Errorf("%d iPods with video are attached; pass --disk \\\\.\\PhysicalDriveN", len(disks))
}

// SysInfo reads this iPod's SysInfoExtended through SCSI pass-through on
// its drive (administrator rights).
func (v VideoDisk) SysInfo() (DeviceInfo, error) {
	info, _, err := ReadSysInfoSG(v.Node)
	if err == nil && v.DiskBytes > 0 {
		info.DiskBytes = v.DiskBytes
	}
	return info, err
}

// readDrive reads n bytes at off from a drive handle, in whole sectors.
func readDrive(h syscall.Handle, sector int, off int64, n int) ([]byte, error) {
	if sector <= 0 {
		sector = 512
	}
	start := off - off%int64(sector)
	end := off + int64(n)
	if r := end % int64(sector); r != 0 {
		end += int64(sector) - r
	}
	buf := aligned(int(end - start))
	if _, err := syscall.Seek(h, start, 0); err != nil {
		return nil, err
	}
	for got := 0; got < len(buf); {
		var m uint32
		if err := syscall.ReadFile(h, buf[got:], &m, nil); err != nil {
			return nil, err
		}
		if m == 0 {
			return nil, fmt.Errorf("short read at %#x", start+int64(got))
		}
		got += int(m)
	}
	return buf[off-start : off-start+int64(n)], nil
}

// FirmwarePartition finds the disk's firmware partition from its partition
// map (FindFirmwarePartition). Windows has no device of its own for it (it
// doesn't read an Apple Partition Map), so its node is the drive with the
// partition's byte offset: \\.\PhysicalDriveN@<offset>, which
// ReadPartition and WriteSectors take.
func (v VideoDisk) FirmwarePartition() (string, FirmwarePartitionLocation, error) {
	if v.SectorSize <= 0 {
		return "", FirmwarePartitionLocation{}, fmt.Errorf("%s: unknown sector size", v.Node)
	}
	h, err := openDrive(v.Node, syscall.GENERIC_READ)
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return "", FirmwarePartitionLocation{}, ErrNeedAdmin
	}
	if err != nil {
		return "", FirmwarePartitionLocation{}, err
	}
	defer syscall.CloseHandle(h)
	loc, err := FindFirmwarePartition(func(off int64, n int) ([]byte, error) {
		return readDrive(h, v.SectorSize, off, n)
	}, v.SectorSize)
	if err != nil {
		return "", loc, fmt.Errorf("%s: %w", v.Node, err)
	}
	if loc.Start%int64(v.SectorSize) != 0 || loc.Size%VideoSectorStep != 0 {
		return "", loc, fmt.Errorf("%s: the firmware partition (%#x, %#x bytes) is not whole sectors",
			v.Node, loc.Start, loc.Size)
	}
	if v.DiskBytes > 0 && loc.Start+loc.Size > v.DiskBytes {
		return "", loc, fmt.Errorf("%s: the firmware partition runs past the disk's end", v.Node)
	}
	return v.Node + videoPartitionSep + strconv.FormatInt(loc.Start, 10), loc, nil
}

// Mounted: nothing to unmount on Windows (see the package comment): the
// firmware partition is never mounted, and the music volume may stay.
func (v VideoDisk) Mounted() ([]string, error) { return nil, nil }

// splitPartition takes FirmwarePartition's node apart.
func splitPartition(node string) (drive string, start int64, err error) {
	i := strings.LastIndex(node, videoPartitionSep)
	if i < 0 {
		return "", 0, fmt.Errorf("%s: not a firmware partition of a drive", node)
	}
	start, err = strconv.ParseInt(node[i+1:], 10, 64)
	return node[:i], start, err
}

// openPartition opens node's drive (write: unbuffered and written
// through, so a read-back reads the disk) and returns it with its sector
// size and the partition's start.
func openPartition(node string, write bool) (syscall.Handle, int, int64, error) {
	drive, start, err := splitPartition(node)
	if err != nil {
		return syscall.InvalidHandle, 0, 0, err
	}
	p, err := syscall.UTF16PtrFromString(drive)
	if err != nil {
		return syscall.InvalidHandle, 0, 0, err
	}
	access, flags := uint32(syscall.GENERIC_READ), uint32(0)
	if write {
		access |= syscall.GENERIC_WRITE
		flags = fileFlagNoBuffering | fileFlagWriteThrough
	}
	h, err := syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil,
		syscall.OPEN_EXISTING, flags, 0)
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return syscall.InvalidHandle, 0, 0, ErrNeedAdmin
	}
	if err != nil {
		return syscall.InvalidHandle, 0, 0, fmt.Errorf("open %s: %w", drive, err)
	}
	sector, _, err := driveGeometry(h)
	if err != nil || sector <= 0 {
		syscall.CloseHandle(h)
		return syscall.InvalidHandle, 0, 0, fmt.Errorf("%s: its sector size can't be read", drive)
	}
	return h, sector, start, nil
}

// ReadPartition reads the whole firmware partition (FirmwarePartition's
// node).
func ReadPartition(node string, size int64) ([]byte, error) {
	h, sector, start, err := openPartition(node, false)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(h)
	data, err := readDrive(h, sector, start, int(size))
	if err != nil {
		return nil, fmt.Errorf("short read of the firmware partition %s: %w", node, err)
	}
	return bytes.Clone(data), nil
}

// WriteSectors writes the step-byte sectors at offsets from data (the
// partition's new contents) to the firmware partition (FirmwarePartition's
// node), unbuffered and written through, then reads every sector back.
// progress, when non-nil, gets the fraction written.
func WriteSectors(node string, data []byte, offsets []int, step int, progress func(float64)) error {
	h, sector, start, err := openPartition(node, true)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	if step%sector != 0 || start%int64(sector) != 0 {
		return fmt.Errorf("%s: %d-byte writes don't fit its %d-byte sectors", node, step, sector)
	}
	buf := aligned(step)
	at := func(off int) error {
		_, err := syscall.Seek(h, start+int64(off), 0)
		return err
	}
	for i, off := range offsets {
		copy(buf, data[off:off+step])
		var n uint32
		if err := at(off); err != nil {
			return fmt.Errorf("write at %#x: %w", off, err)
		}
		if err := syscall.WriteFile(h, buf, &n, nil); err != nil || int(n) != step {
			return fmt.Errorf("write at %#x: %v (%d bytes)", off, err, n)
		}
		if progress != nil && i%64 == 0 {
			progress(float64(i) / float64(len(offsets)))
		}
	}
	if err := syscall.FlushFileBuffers(h); err != nil {
		return fmt.Errorf("flush: %w", err)
	}
	for _, off := range offsets {
		var n uint32
		if err := at(off); err != nil {
			return fmt.Errorf("read back at %#x: %w", off, err)
		}
		if err := syscall.ReadFile(h, buf, &n, nil); err != nil || int(n) != step {
			return fmt.Errorf("read back at %#x: %v (%d bytes)", off, err, n)
		}
		if !bytes.Equal(buf, data[off:off+step]) {
			return fmt.Errorf("read-back differs at %#x", off)
		}
	}
	if progress != nil {
		progress(1)
	}
	return nil
}

// volumesOn lists the drive letters (C:) whose volume is on disk number.
func volumesOn(number int) []string {
	var out []string
	for c := 'A'; c <= 'Z'; c++ {
		letter := string(c) + ":"
		h, err := openDrive(`\\.\`+letter, 0)
		if err != nil {
			continue
		}
		var buf [64]byte
		var n uint32
		err = syscall.DeviceIoControl(h, ioctlVolumeGetVolumeDiskExtents, nil, 0, &buf[0], uint32(len(buf)), &n, nil)
		syscall.CloseHandle(h)
		// VOLUME_DISK_EXTENTS: NumberOfDiskExtents, padding, then
		// DISK_EXTENT{DiskNumber, padding, StartingOffset, ExtentLength}.
		if err == nil && n >= 16 && *(*uint32)(unsafe.Pointer(&buf[0])) > 0 &&
			int(*(*uint32)(unsafe.Pointer(&buf[8]))) == number {
			out = append(out, letter)
		}
	}
	return out
}

// ejectVideoDrive flushes the music volume on drive and ejects the iPod
// (SCSI START STOP UNIT with LoEj, as iTunes does): it leaves disk mode and
// restarts into its firmware.
func ejectVideoDrive(drive string) error {
	if i := strings.LastIndex(drive, videoPartitionSep); i >= 0 {
		drive = drive[:i]
	}
	number, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(drive), `\\.\physicaldrive`))
	if err != nil {
		return fmt.Errorf("%s: not a physical drive", drive)
	}
	for _, letter := range volumesOn(number) {
		if h, err := openDrive(`\\.\`+letter, syscall.GENERIC_READ|syscall.GENERIC_WRITE); err == nil {
			_ = syscall.FlushFileBuffers(h)
			syscall.CloseHandle(h)
		}
	}
	s, err := openIPodSCSI(drive)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(s.h)
	if _, err := s.Command([]byte{scsiStartStopUnit, 0, 0, 0, 0x02, 0}, nil, 0, 10*time.Second); err != nil {
		return fmt.Errorf("eject %s: %w", drive, err)
	}
	return nil
}
