// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package device

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// The iPod with video's firmware partition on macOS: the iPod stays with
// the system's storage driver, and its raw disk (/dev/rdiskN) is read and
// written as root (the command line reruns itself with sudo; the app's
// password dialog). Reading works with the music volume mounted; macOS
// refuses to open a disk for writing while a volume on it is ("Resource
// busy"), so diskutil unmounts it right before the write (UnmountToWrite),
// and ejects the iPod at the end, which makes it leave disk mode and
// restart. diskutil finds it (isVideoDisk).
//
// Its details come from the volume's iPod_Control/Device/SysInfoExtended,
// as the iPod classic's do here (sysinfo_darwin.go): macOS closes the SCSI
// pages to programs. That file is the one Finder last kept, so after an
// install it can't tell which build started (VideoChecksStart).

// ErrVideoNotHere is never returned on macOS (kept for the shared code).
var ErrVideoNotHere = errors.New("the iPod with video is not supported on this system")

// VideoChecksStart says whether this system can read which build a 5.5G
// started after an install: not on macOS (see above).
const VideoChecksStart = false

// diskutilRun runs diskutil (tests replace it).
var diskutilRun = func(args ...string) ([]byte, error) {
	out, err := exec.Command("/usr/sbin/diskutil", args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			// Some of its failures (an unmount refused) are on stdout.
			for _, said := range [][]byte{exit.Stderr, out} {
				if s := strings.TrimSpace(string(said)); s != "" {
					return nil, fmt.Errorf("diskutil %s: %s", strings.Join(args, " "), s)
				}
			}
		}
		return nil, fmt.Errorf("diskutil %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

func diskutilPlist(args ...string) (map[string]any, error) {
	args = diskutilPlistArgs(args...)
	out, err := diskutilRun(args...)
	if err != nil {
		return nil, err
	}
	v, err := parsePlist(out)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("diskutil %s: not a dictionary", strings.Join(args, " "))
	}
	return m, nil
}

// VideoDisk is an iPod with video attached to the system as a disk.
type VideoDisk struct {
	Name       string // the disk's identifier, e.g. "disk4"
	Node       string // /dev/disk4
	Serial     string // the USB serial number, where known ("" here)
	SectorSize int    // the logical sector size the disk reports
	DiskBytes  int64
}

// VideoAccess is how this process reaches an iPod with video's disk: on
// macOS directly, as root, with the unmount and the eject done here.
type VideoAccess struct {
	Unmount        func(disk string) error // nil: finding and reading it need none
	UnmountToWrite func(disk string) error // right before the write
	UserUnmounts   bool                    // false: never the user (Linux's)
	PowerOff       func(disk string) error
}

// CurrentVideoAccess: the music volume is unmounted right before the write,
// and the iPod ejected after it.
func CurrentVideoAccess() VideoAccess {
	run := func(verb string) func(string) error {
		return func(disk string) error {
			_, err := diskutilRun(verb, strings.TrimPrefix(diskPath(disk), "/dev/"))
			return err
		}
	}
	return VideoAccess{UnmountToWrite: run("unmountDisk"), PowerOff: run("eject")}
}

// UseUDisksForVideo is Linux-only: a no-op here.
func UseUDisksForVideo() {}

// FindVideoDisks lists the iPods with video attached as disks.
func FindVideoDisks() ([]VideoDisk, error) {
	list, err := diskutilPlist("list", "external", "physical")
	if err != nil {
		return nil, err
	}
	var out []VideoDisk
	for _, w := range plistList(list, "WholeDisks") {
		id, _ := w.(string)
		if id == "" {
			continue
		}
		info, err := diskutilPlist("info", id)
		if err != nil || !isVideoDisk(info, onlyVideoAttached) {
			continue
		}
		size := plistInt(info, "Size")
		if size == 0 {
			size = plistInt(info, "TotalSize")
		}
		out = append(out, VideoDisk{Name: id, Node: "/dev/" + id,
			SectorSize: int(plistInt(info, "DeviceBlockSize")), DiskBytes: size})
	}
	return out, nil
}

// OpenVideoDisk returns the iPod with video at node (/dev/diskN), or the
// only one attached when node is "".
func OpenVideoDisk(node string) (VideoDisk, error) {
	disks, err := FindVideoDisks()
	if err != nil {
		return VideoDisk{}, err
	}
	if node != "" {
		want := strings.TrimPrefix(strings.TrimPrefix(node, "/dev/"), "r")
		for _, d := range disks {
			if d.Name == want {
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
	return VideoDisk{}, fmt.Errorf("%d iPods with video are attached; pass --disk /dev/diskN", len(disks))
}

// mountPoints lists the mounted volumes on the disk's partitions.
func (v VideoDisk) mountPoints() []string {
	list, err := diskutilPlist("list", v.Name)
	if err != nil {
		return nil
	}
	var out []string
	for _, d := range plistList(list, "AllDisksAndPartitions") {
		dm, _ := d.(map[string]any)
		if mp := plistString(dm, "MountPoint"); mp != "" {
			out = append(out, mp)
		}
		for _, p := range plistList(dm, "Partitions") {
			if mp := plistString(p.(map[string]any), "MountPoint"); mp != "" {
				out = append(out, mp)
			}
		}
	}
	return out
}

// SysInfo reads the iPod's details from its music volume's
// SysInfoExtended (sysinfo_darwin.go).
func (v VideoDisk) SysInfo() (DeviceInfo, error) {
	for _, mp := range v.mountPoints() {
		if _, err := os.Stat(sysInfoPath(mp)); err != nil {
			continue
		}
		info, _, err := ReadSysInfoSG(mp)
		if err == nil && v.DiskBytes > 0 {
			info.DiskBytes = v.DiskBytes
		}
		return info, err
	}
	return DeviceInfo{}, ErrNoIPodSG
}

// diskPath is the whole disk's node of a disk, raw disk or partition node.
func diskPath(node string) string {
	if i := strings.LastIndex(node, videoPartitionSep); i >= 0 {
		node = node[:i]
	}
	return "/dev/" + strings.TrimPrefix(strings.TrimPrefix(node, "/dev/"), "r")
}

// rawPath is the raw (unbuffered) node of a disk: /dev/rdiskN.
func rawPath(disk string) string {
	return "/dev/r" + strings.TrimPrefix(diskPath(disk), "/dev/")
}

const videoPartitionSep = "@" // FirmwarePartition's node: /dev/rdiskN@<byte offset>

// alignedBuf returns an n-byte page-aligned slice (raw-disk I/O).
func alignedBuf(n int) []byte {
	buf := make([]byte, n+4096)
	off := (4096 - int(uintptr(unsafe.Pointer(&buf[0]))&4095)) & 4095
	return buf[off : off+n]
}

// readRaw reads n bytes at off from a raw disk, in whole sectors.
func readRaw(f *os.File, sector int, off int64, n int) ([]byte, error) {
	start := off - off%int64(sector)
	end := off + int64(n)
	if r := end % int64(sector); r != 0 {
		end += int64(sector) - r
	}
	buf := alignedBuf(int(end - start))
	if _, err := f.ReadAt(buf, start); err != nil {
		return nil, err
	}
	return buf[off-start : off-start+int64(n)], nil
}

// FirmwarePartition finds the disk's firmware partition from its partition
// map (FindFirmwarePartition), read from the raw disk (as root). Its node
// is the raw disk with the partition's byte offset, /dev/rdiskN@<offset>,
// which ReadPartition and WriteSectors take.
func (v VideoDisk) FirmwarePartition() (string, FirmwarePartitionLocation, error) {
	if v.SectorSize <= 0 {
		return "", FirmwarePartitionLocation{}, fmt.Errorf("%s: unknown sector size", v.Node)
	}
	f, err := os.Open(rawPath(v.Node))
	if err != nil {
		return "", FirmwarePartitionLocation{}, err
	}
	defer f.Close()
	loc, err := FindFirmwarePartition(func(off int64, n int) ([]byte, error) {
		return readRaw(f, v.SectorSize, off, n)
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
	return rawPath(v.Node) + videoPartitionSep + strconv.FormatInt(loc.Start, 10), loc, nil
}

// Mounted: nothing to unmount on macOS before the write itself
// (UnmountToWrite).
func (v VideoDisk) Mounted() ([]string, error) { return nil, nil }

// openPartition opens FirmwarePartition's node: the raw disk, its sector
// size, the partition's start.
func openPartition(node string, write bool) (*os.File, int, int64, error) {
	i := strings.LastIndex(node, videoPartitionSep)
	if i < 0 {
		return nil, 0, 0, fmt.Errorf("%s: not a firmware partition of a disk", node)
	}
	start, err := strconv.ParseInt(node[i+1:], 10, 64)
	if err != nil {
		return nil, 0, 0, err
	}
	flag := os.O_RDONLY
	if write {
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(node[:i], flag, 0)
	if err != nil {
		return nil, 0, 0, err
	}
	var sector uint32
	const dkiocGetBlockSize = 0x40046418 // DKIOCGETBLOCKSIZE
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), dkiocGetBlockSize,
		uintptr(unsafe.Pointer(&sector))); errno != 0 || sector == 0 {
		f.Close()
		return nil, 0, 0, fmt.Errorf("%s: its block size can't be read", node[:i])
	}
	return f, int(sector), start, nil
}

// ReadPartition reads the whole firmware partition (FirmwarePartition's
// node).
func ReadPartition(node string, size int64) ([]byte, error) {
	f, sector, start, err := openPartition(node, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := readRaw(f, sector, start, int(size))
	if err != nil {
		return nil, fmt.Errorf("short read of the firmware partition %s: %w", node, err)
	}
	return bytes.Clone(data), nil
}

// WriteSectors writes the step-byte sectors at offsets from data (the
// partition's new contents) to the firmware partition through the raw
// disk (unbuffered: each write is on the iPod when it returns) and reads
// every sector back. There is no sync: F_FULLFSYNC and fsync are a file
// system's, and an error of theirs would fail a write that is complete.
// Rockbox's ipodpatcher has none either, and the eject after it flushes.
// progress, when non-nil, gets the fraction written.
func WriteSectors(node string, data []byte, offsets []int, step int, progress func(float64)) error {
	f, sector, start, err := openPartition(node, true)
	if err != nil {
		return err
	}
	defer f.Close()
	if step%sector != 0 || start%int64(sector) != 0 {
		return fmt.Errorf("%s: %d-byte writes don't fit its %d-byte sectors", node, step, sector)
	}
	buf := alignedBuf(step)
	for i, off := range offsets {
		copy(buf, data[off:off+step])
		if _, err := f.WriteAt(buf, start+int64(off)); err != nil {
			return fmt.Errorf("write at %#x: %w", off, err)
		}
		if progress != nil && i%64 == 0 {
			progress(float64(i) / float64(len(offsets)))
		}
	}
	for _, off := range offsets {
		if _, err := f.ReadAt(buf, start+int64(off)); err != nil {
			return fmt.Errorf("read back at %#x: %w", off, err)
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
