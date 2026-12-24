// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package device

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestAttachedOnBusSysfs: the iPods from a sysfs tree as this host had
// them (a Classic in disk mode on 1-2, a 5.5G on 1-9), plus a Classic in
// DFU behind a hub, an interface directory and another vendor's device.
func TestAttachedOnBusSysfs(t *testing.T) {
	sys := t.TempDir()
	dev := func(name string, attrs map[string]string) {
		dir := filepath.Join(sys, "bus", "usb", "devices", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for k, v := range attrs {
			if err := os.WriteFile(filepath.Join(dir, k), []byte(v+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	dev("usb1", map[string]string{"idVendor": "1d6b", "idProduct": "0002"})
	dev("1-9", map[string]string{"idVendor": "05ac", "idProduct": "1209", "serial": "000A2700150A0CFA"})
	dev("1-2", map[string]string{"idVendor": "05ac", "idProduct": "1261", "serial": "000A270021414D71"})
	dev("1-2:1.0", map[string]string{"idVendor": "05ac", "idProduct": "1261"})
	dev("3-1.4", map[string]string{"idVendor": "05ac", "idProduct": "1223", "serial": "CPID:8702 boot ROM"})
	dev("1-5", map[string]string{"idVendor": "05ac", "idProduct": "12a8", "serial": "an iPhone"})
	saved := sysfsRoot
	sysfsRoot = sys
	t.Cleanup(func() { sysfsRoot = saved })

	got, ok := AttachedIPods()
	want := []AttachedIPod{
		{Kind: KindClassic, Mode: ModeDisk, Serial: "000A270021414D71", Port: "1-2", PID: USBMSProductID},
		{Kind: KindVideo, Mode: ModeDisk, Serial: "000A2700150A0CFA", Port: "1-9", PID: IPodVideoProductID},
		{Kind: KindClassic, Mode: ModeDFU, Port: "3-1.4", PID: USBProductDFU},
	}
	if !VideoSupport { // the iPod with video is no iPod this build knows
		want = slices.Delete(want, 1, 2)
	}
	if !ok || len(got) != len(want) {
		t.Fatalf("got %+v, %v", got, ok)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	several := "3 iPods are connected (iPod classic 000A270021414D71, iPod with video " +
		"000A2700150A0CFA, iPod classic in DFU mode): unplug all but the one to work on"
	if !VideoSupport {
		several = "2 iPods are connected (iPod classic 000A270021414D71, iPod classic in DFU mode): " +
			"unplug all but the one to work on"
	}
	if err := SeveralIPods(got); err == nil || err.Error() != several {
		t.Fatalf("got %v", err)
	}
}

// TestLiveListIPodsMatchesSysfs: libusb's list (what macOS and Windows
// use) names the same iPods, ports and serials as sysfs. It only reads
// descriptors (as lsusb -v does). WHEELHOUSE_TEST_LIVE_LIST=1, with iPods
// connected and access to them.
func TestLiveListIPodsMatchesSysfs(t *testing.T) {
	if os.Getenv("WHEELHOUSE_TEST_LIVE_LIST") == "" {
		t.Skip("set WHEELHOUSE_TEST_LIVE_LIST=1 with iPods connected")
	}
	fromSysfs, _ := attachedOnBus()
	fromLibusb, ok := attachedLibusb()
	if !ok {
		t.Fatal("no libusb")
	}
	for _, l := range fromLibusb {
		t.Logf("libusb: %s, %s mode, serial %q, port %s", l.Kind, l.Mode, l.Serial, l.Port)
	}
	if len(fromSysfs) != len(fromLibusb) {
		t.Fatalf("%d iPods in sysfs, %d in libusb's list", len(fromSysfs), len(fromLibusb))
	}
	for _, s := range fromSysfs {
		found := false
		for _, l := range fromLibusb {
			if l.Port == s.Port && l.PID == s.PID && (l.Serial == "" || SameSerial(l.Serial, s.Serial)) {
				found = true
			}
		}
		if !found {
			t.Errorf("%+v not in libusb's list", s)
		}
	}
}

// TestWaitDFUSaysWhyItCantOpen: an iPod in DFU that the bus lists but
// libusb can't open (here: a port with nothing on it) ends the wait with
// OpenError after openGrace, not with a silent timeout.
func TestWaitDFUSaysWhyItCantOpen(t *testing.T) {
	saved, savedPoll, savedGrace := attachedIPods, waitPoll, openGrace
	t.Cleanup(func() { attachedIPods, waitPoll, openGrace = saved, savedPoll, savedGrace })
	waitPoll, openGrace = time.Millisecond, 100*time.Millisecond
	if ctx, err := NewUSBContext(); err != nil {
		t.Skip(err)
	} else {
		ctx.Close()
	}
	ghost := AttachedIPod{Kind: KindClassic, Mode: ModeDFU, Port: "99-9", PID: USBProductDFU}
	attachedIPods = func() ([]AttachedIPod, bool) { return []AttachedIPod{ghost}, true }
	start := time.Now()
	_, err := WaitDFU(time.Minute, &Binding{Kind: KindClassic, Port: "99-9"})
	if !errors.Is(err, ErrCantOpen) {
		t.Fatalf("err = %v, want ErrCantOpen", err)
	}
	if errors.Is(err, ErrTimedOut) || time.Since(start) > 10*time.Second {
		t.Fatalf("waited %s for %v", time.Since(start), err)
	}
	if !strings.Contains(err.Error(), "setup-usb") {
		t.Errorf("no advice in %q", err)
	}
	t.Log(err)
}
