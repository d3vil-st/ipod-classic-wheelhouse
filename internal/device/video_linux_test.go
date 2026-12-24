// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && video

package device

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// fakeVideoSys builds a sysfs tree with one USB disk sdb (vid:pid given),
// its partitions sdb1 (the firmware partition at 2048-byte block 4 of a
// DOS table) and sdb2, and a /dev holding sdb (the partition table) and
// sdb1 (a plain file standing in for the partition).
func fakeVideoSys(t *testing.T, pid string, fwPart []byte) (sys, dev string) {
	t.Helper()
	root := t.TempDir()
	sys, dev = filepath.Join(root, "sys"), filepath.Join(root, "dev")
	usb := filepath.Join(sys, "devices", "pci0000:00", "usb1", "1-2")
	disk := filepath.Join(usb, "1-2:1.0", "host6", "target6:0:0", "6:0:0:0")
	block := filepath.Join(disk, "block", "sdb")
	write := func(path, s string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(usb, "idVendor"), "05ac")
	write(filepath.Join(usb, "idProduct"), pid)
	write(filepath.Join(usb, "serial"), "000A27001234ABCD")
	write(filepath.Join(disk, "vendor"), "Apple")
	write(filepath.Join(disk, "model"), "iPod")
	write(filepath.Join(block, "queue", "logical_block_size"), "2048")
	write(filepath.Join(block, "size"), "1000000")
	fwStart, fwSectors := int64(4*2048), int64(len(fwPart))
	write(filepath.Join(block, "sdb1", "partition"), "1")
	write(filepath.Join(block, "sdb1", "start"), itoa(fwStart/512))
	write(filepath.Join(block, "sdb1", "size"), itoa(fwSectors/512))
	write(filepath.Join(block, "sdb2", "partition"), "2")
	write(filepath.Join(block, "sdb2", "start"), itoa(fwStart/512+fwSectors/512))
	write(filepath.Join(block, "sdb2", "size"), "800000")
	// The block device's link to its SCSI device, and /sys/class/block
	// links, as the kernel has them.
	if err := os.Symlink("../..", filepath.Join(block, "device")); err != nil {
		t.Fatal(err)
	}
	classBlock := filepath.Join(sys, "class", "block")
	if err := os.MkdirAll(classBlock, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"sdb": block, "sdb1": filepath.Join(block, "sdb1"),
		"sdb2": filepath.Join(block, "sdb2")} {
		if err := os.Symlink(target, filepath.Join(classBlock, name)); err != nil {
			t.Fatal(err)
		}
	}
	busDevices := filepath.Join(sys, "bus", "usb", "devices")
	if err := os.MkdirAll(busDevices, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(usb, filepath.Join(busDevices, "1-2")); err != nil {
		t.Fatal(err)
	}

	mbr := make([]byte, 512)
	mbr[510], mbr[511] = 0x55, 0xaa
	e := mbr[0x1be:]
	binary.LittleEndian.PutUint32(e[8:], uint32(fwStart/2048))
	binary.LittleEndian.PutUint32(e[12:], uint32(fwSectors/2048))
	e = mbr[0x1be+16:]
	e[4] = 0x0b
	binary.LittleEndian.PutUint32(e[8:], uint32((fwStart+fwSectors)/2048))
	binary.LittleEndian.PutUint32(e[12:], 100000)
	if err := os.MkdirAll(dev, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev, "sdb"), mbr, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev, "sdb1"), fwPart, 0o644); err != nil {
		t.Fatal(err)
	}
	return sys, dev
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func useFakeSys(t *testing.T, sys, dev, mounts string) {
	t.Helper()
	oldSys, oldDev, oldMounts := sysfsRoot, devRoot, procMounts
	sysfsRoot, devRoot = sys, dev
	procMounts = filepath.Join(t.TempDir(), "mounts")
	if err := os.WriteFile(procMounts, []byte(mounts), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sysfsRoot, devRoot, procMounts = oldSys, oldDev, oldMounts })
}

func TestVideoDiskDiscoveryAndWrite(t *testing.T) {
	f := newFakeFW(t)
	part := f.device(f.stockImages()...)
	sys, dev := fakeVideoSys(t, "1209", part)
	useFakeSys(t, sys, dev, "/dev/sda1 / ext4 rw 0 0\n/dev/sdba1 /mnt/other vfat rw 0 0\n")

	if got, ok := AttachedIPods(); !ok || len(got) != 1 || got[0] != (AttachedIPod{Kind: KindVideo,
		Mode: ModeDisk, Serial: "000A27001234ABCD", Port: "1-2", PID: IPodVideoProductID}) {
		t.Fatalf("AttachedIPods: %+v, %v", got, ok)
	}
	v, err := OpenVideoDisk("")
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "sdb" || v.SectorSize != 2048 || v.Serial != "000A27001234ABCD" || v.Node != filepath.Join(dev, "sdb") {
		t.Fatalf("got %+v", v)
	}
	if m, err := v.Mounted(); err != nil || len(m) != 0 {
		t.Fatalf("Mounted: %v, %v (sdba is another disk)", m, err)
	}
	node, loc, err := v.FirmwarePartition()
	if err != nil || node != filepath.Join(dev, "sdb1") || loc.Scheme != "mbr" || loc.Size != int64(len(part)) {
		t.Fatalf("FirmwarePartition: %q %+v %v", node, loc, err)
	}
	current, err := ReadPartition(node, loc.Size)
	if err != nil || !bytes.Equal(current, part) {
		t.Fatalf("ReadPartition: %v", err)
	}

	// Write a plan for a patched osos back and read the file again.
	patched := append([]byte(nil), part...)
	patched[0x5000] ^= 0xff
	if err := os.WriteFile(node, patched, 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanVideoRestore(patched, f.apple, v.SectorSize, f.pins)
	if err != nil || len(plan.Sectors) != 1 {
		t.Fatalf("plan: %v, %d sectors", err, len(plan.Sectors))
	}
	if err := WriteSectors(node, plan.Partition, plan.Sectors, VideoSectorStep, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(node); !bytes.Equal(got, part) {
		t.Fatal("the partition is not Apple's after the write")
	}
}

func TestVideoDiskRefusals(t *testing.T) {
	f := newFakeFW(t)
	part := f.device(f.stockImages()...)

	// A Classic (05ac:1261) is not an iPod with video.
	sys, dev := fakeVideoSys(t, "1261", part)
	useFakeSys(t, sys, dev, "")
	if got, _ := AttachedIPods(); len(got) != 1 || got[0].Kind != KindClassic || got[0].Mode != ModeDisk {
		t.Fatalf("AttachedIPods on a Classic: %+v", got)
	}
	if _, err := OpenVideoDisk(""); err == nil {
		t.Fatal("OpenVideoDisk accepted a Classic")
	}

	// Mounted partitions are reported.
	sys, dev = fakeVideoSys(t, "1209", part)
	useFakeSys(t, sys, dev, filepath.Join(dev, "sdb2")+" /run/media/x/IPOD vfat rw 0 0\n")
	v, err := OpenVideoDisk("")
	if err != nil {
		t.Fatal(err)
	}
	if m, err := v.Mounted(); err != nil || len(m) != 1 {
		t.Fatalf("Mounted: %v, %v", m, err)
	}
	if _, err := OpenVideoDisk(filepath.Join(dev, "sdb1")); err == nil {
		t.Fatal("OpenVideoDisk accepted a partition node")
	}

	if !onDisk("sdb", "sdb") || !onDisk("sdb12", "sdb") || onDisk("sdba", "sdb") || onDisk("sda1", "sdb") {
		t.Fatal("onDisk")
	}
}
