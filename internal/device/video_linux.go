// SPDX-License-Identifier: GPL-3.0-only

//go:build linux

package device

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The iPod with video's firmware partition as a block device: the iPod
// stays in its normal USB disk mode with the kernel's usb-storage driver
// bound, and the partition is read and written through /dev (port of
// bluewheel/flash.py video_disk, firmware_partition, mounted and the write
// loop of flash_video; device-tested there on a 5.5G).

// sysfsRoot is "/sys"; tests point it at a fake tree.
var sysfsRoot = "/sys"

// devRoot is "/dev"; tests point it at a directory of plain files.
var devRoot = "/dev"

// procMounts is the mount table.
var procMounts = "/proc/mounts"

// VideoDisk is an iPod with video attached to the system as a disk.
type VideoDisk struct {
	Name       string // the kernel's name, e.g. "sdb"
	Node       string // its node, e.g. /dev/sdb
	Serial     string // the USB serial number (the FireWire GUID)
	SectorSize int    // the logical sector size the disk reports
	DiskBytes  int64
}

// FindVideoDisks lists the iPods with video (USB 05ac:1209) attached as
// SCSI disks.
func FindVideoDisks() ([]VideoDisk, error) {
	entries, err := os.ReadDir(filepath.Join(sysfsRoot, "class", "block"))
	if err != nil {
		return nil, err
	}
	var out []VideoDisk
	for _, e := range entries {
		dir := filepath.Join(sysfsRoot, "class", "block", e.Name())
		if _, err := os.Stat(filepath.Join(dir, "partition")); err == nil {
			continue // a partition, not a disk
		}
		read := func(p string) string {
			b, _ := os.ReadFile(filepath.Join(dir, p))
			return strings.TrimSpace(string(b))
		}
		if read("device/vendor") != "Apple" || read("device/model") != "iPod" {
			continue
		}
		usb, ok := usbAncestor(dir)
		if !ok {
			continue
		}
		readUSB := func(p string) string {
			b, _ := os.ReadFile(filepath.Join(usb, p))
			return strings.TrimSpace(string(b))
		}
		if readUSB("idVendor") != fmt.Sprintf("%04x", USBVendorID) ||
			readUSB("idProduct") != fmt.Sprintf("%04x", IPodVideoProductID) {
			continue
		}
		ss, _ := strconv.Atoi(read("queue/logical_block_size"))
		sectors, _ := strconv.ParseInt(read("size"), 10, 64)
		out = append(out, VideoDisk{Name: e.Name(), Node: filepath.Join(devRoot, e.Name()),
			Serial: readUSB("serial"), SectorSize: ss, DiskBytes: sectors * 512})
	}
	return out, nil
}

// usbAncestor is the USB device directory (the one with idVendor) above a
// block device's sysfs directory.
func usbAncestor(blockDir string) (string, bool) {
	p, err := filepath.EvalSymlinks(blockDir)
	if err != nil {
		return "", false
	}
	root, _ := filepath.EvalSymlinks(sysfsRoot)
	for p != root && p != "/" && p != "." {
		if _, err := os.Stat(filepath.Join(p, "idVendor")); err == nil {
			return p, true
		}
		p = filepath.Dir(p)
	}
	return "", false
}

// OpenVideoDisk returns the iPod with video at node (e.g. /dev/sdb), or
// the only one attached when node is "".
func OpenVideoDisk(node string) (VideoDisk, error) {
	disks, err := FindVideoDisks()
	if err != nil {
		return VideoDisk{}, err
	}
	if node != "" {
		real, err := filepath.EvalSymlinks(node)
		if err != nil {
			return VideoDisk{}, err
		}
		for _, d := range disks {
			if d.Node == real || d.Node == node {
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
	return VideoDisk{}, fmt.Errorf("%d iPods with video are attached; pass --disk /dev/sdX", len(disks))
}

// SysInfo reads this iPod's SysInfoExtended through its own SCSI generic
// node (INQUIRY only; usb-storage stays bound). A 5.5G answers with
// UpdaterFamilyID 25 and FamilyID 6 (seen on 000A2700150A0CFA).
func (v VideoDisk) SysInfo() (DeviceInfo, error) {
	nodes, _ := filepath.Glob(filepath.Join(sysfsRoot, "class", "block", v.Name, "device", "scsi_generic", "sg*"))
	if len(nodes) != 1 {
		return DeviceInfo{}, fmt.Errorf("%s: no SCSI generic node", v.Node)
	}
	info, _, err := ReadSysInfoSG(filepath.Join(devRoot, filepath.Base(nodes[0])))
	return info, err
}

// FirmwarePartition finds the disk's firmware partition from its partition
// map (FindFirmwarePartition) and checks that the kernel made the same
// partition of it. Returns the partition's node and location.
func (v VideoDisk) FirmwarePartition() (string, FirmwarePartitionLocation, error) {
	if v.SectorSize <= 0 {
		return "", FirmwarePartitionLocation{}, fmt.Errorf("%s: unknown sector size", v.Node)
	}
	f, err := os.Open(v.Node)
	if err != nil {
		return "", FirmwarePartitionLocation{}, err
	}
	defer f.Close()
	loc, err := FindFirmwarePartition(func(off int64, n int) ([]byte, error) {
		b := make([]byte, n)
		got, err := f.ReadAt(b, off)
		if err != nil && !(errors.Is(err, io.EOF) && got == n) {
			return nil, err
		}
		return b, nil
	}, v.SectorSize)
	if err != nil {
		return "", loc, fmt.Errorf("%s: %w", v.Node, err)
	}
	parts, _ := filepath.Glob(filepath.Join(sysfsRoot, "class", "block", v.Name, v.Name+"*"))
	for _, p := range parts {
		start, err1 := readSysInt(filepath.Join(p, "start"))
		size, err2 := readSysInt(filepath.Join(p, "size"))
		if err1 != nil || err2 != nil || start*512 != loc.Start {
			continue
		}
		if size*512 != loc.Size {
			return "", loc, fmt.Errorf("%s: its size differs from the partition map", filepath.Base(p))
		}
		return filepath.Join(devRoot, filepath.Base(p)), loc, nil
	}
	return "", loc, fmt.Errorf("%s: the kernel has no partition at %#x", v.Node, loc.Start)
}

func readSysInt(path string) (int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}

// Mounted lists the mounted filesystems on the disk or its partitions.
func (v VideoDisk) Mounted() ([]string, error) {
	f, err := os.Open(procMounts)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 2 {
			continue
		}
		dev := fields[0]
		if real, err := filepath.EvalSymlinks(dev); err == nil {
			dev = real
		}
		if onDisk(filepath.Base(dev), v.Name) && strings.HasPrefix(dev, devRoot+"/") {
			out = append(out, fields[0]+" on "+fields[1])
		}
	}
	return out, s.Err()
}

// onDisk: is block device name (sdb, sdb2) the disk disk or one of its
// partitions (not sdba)?
func onDisk(name, disk string) bool {
	rest, ok := strings.CutPrefix(name, disk)
	if !ok {
		return false
	}
	_, err := strconv.Atoi(rest)
	return rest == "" || err == nil
}

// ReadPartition reads the whole partition at node.
func ReadPartition(node string, size int64) ([]byte, error) {
	f, err := os.Open(node)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, size)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, fmt.Errorf("short read of the firmware partition %s: %w", node, err)
	}
	return data, nil
}

// blkflsbuf drops a block device's buffer cache, so a read-back reads the
// disk (BLKFLSBUF; bluewheel flash.py).
const blkflsbuf = 0x1261

// WriteSectors writes the step-byte sectors at offsets from data (the
// partition's new contents) to the partition at node, syncs, drops the
// cache and reads every sector back. progress, when non-nil, gets the
// fraction written.
func WriteSectors(node string, data []byte, offsets []int, step int, progress func(float64)) error {
	f, err := os.OpenFile(node, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	for i, off := range offsets {
		if _, err := f.WriteAt(data[off:off+step], int64(off)); err != nil {
			return fmt.Errorf("write at %#x: %w", off, err)
		}
		if progress != nil && i%64 == 0 {
			progress(float64(i) / float64(len(offsets)))
		}
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), blkflsbuf, 0); errno != 0 &&
		errno != syscall.ENOTTY { // a plain file (tests) has no buffer cache to drop
		return fmt.Errorf("flush the buffer cache: %w", errno)
	}
	back := make([]byte, step)
	for _, off := range offsets {
		if _, err := f.ReadAt(back, int64(off)); err != nil {
			return fmt.Errorf("read back at %#x: %w", off, err)
		}
		if string(back) != string(data[off:off+step]) {
			return fmt.Errorf("read-back differs at %#x", off)
		}
	}
	if progress != nil {
		progress(1)
	}
	return nil
}
