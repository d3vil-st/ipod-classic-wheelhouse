// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	classicDisk = AttachedIPod{Kind: KindClassic, Mode: ModeDisk, Serial: "000A270021414D71", Port: "1-2"}
	classicDFU  = AttachedIPod{Kind: KindClassic, Mode: ModeDFU, Port: "1-2"}
	video       = AttachedIPod{Kind: KindVideo, Mode: ModeDisk, Serial: "000A2700150A0CFA", Port: "1-9"}
	otherDisk   = AttachedIPod{Kind: KindClassic, Mode: ModeDisk, Serial: "000A27001111AAAA", Port: "1-3"}
)

func TestSeveralIPodsMessage(t *testing.T) {
	err := SeveralIPods([]AttachedIPod{classicDisk, video})
	want := "2 iPods are connected (iPod classic 000A270021414D71, iPod with video 000A2700150A0CFA): " +
		"unplug all but the one to work on"
	if err == nil || err.Error() != want || !errors.Is(err, ErrSeveralIPods) {
		t.Fatalf("got %v", err)
	}
	err = SeveralIPods([]AttachedIPod{classicDFU, video, {Mode: ModeDisk}})
	if !strings.HasPrefix(err.Error(), "3 iPods are connected (iPod classic in DFU mode, iPod with video 000A2700150A0CFA, iPod)") {
		t.Fatalf("got %v", err)
	}
	if SeveralIPods([]AttachedIPod{video}) != nil || SeveralIPods(nil) != nil {
		t.Fatal("one iPod refused")
	}
}

// TestBindingCheck: the check at each reconnect of a run, as the iPod (or
// another one) shows up on the bus.
func TestBindingCheck(t *testing.T) {
	inDisk := &Binding{Kind: KindClassic, Serial: "000A270021414D71", Port: "1-2"}
	inDFUOnly := &Binding{Kind: KindClassic, Port: "1-2"} // an install that started in DFU
	moved := classicDFU
	moved.Port = "1-3"
	lower := classicDisk
	lower.Serial = "000a270021414d71"
	cases := []struct {
		name       string
		b          *Binding
		list       []AttachedIPod
		kind, mode string
		want       error  // nil, ErrNotAttached, ErrSeveralIPods, ErrOtherIPod
		msg        string // in the error
	}{
		{"start: nothing bound, one Classic", nil, []AttachedIPod{classicDisk}, KindClassic, ModeDisk, nil, ""},
		{"start: two iPods", nil, []AttachedIPod{classicDisk, video}, KindClassic, ModeDisk, ErrSeveralIPods,
			"2 iPods are connected"},
		{"start: two iPods, one in DFU", nil, []AttachedIPod{classicDFU, video}, KindClassic, ModeDFU,
			ErrSeveralIPods, "iPod classic in DFU mode"},
		{"start: a lone 5.5G, a Classic waited for", nil, []AttachedIPod{video}, KindClassic, ModeDisk,
			ErrNotAttached, ""},
		{"nothing connected", inDisk, nil, KindClassic, ModeDisk, ErrNotAttached, ""},
		{"DFU entry: same port", inDisk, []AttachedIPod{classicDFU}, KindClassic, ModeDFU, nil, ""},
		{"DFU entry: still in disk mode", inDisk, []AttachedIPod{classicDisk}, KindClassic, ModeDFU,
			ErrNotAttached, ""},
		{"DFU entry: port changed", inDisk, []AttachedIPod{moved}, KindClassic, ModeDFU, ErrOtherIPod,
			"the iPod in DFU mode is on USB port 1-3, not on port 1-2, where iPod classic 000A270021414D71 was: in DFU mode"},
		{"DFU re-entry: port changed, no serial yet", inDFUOnly, []AttachedIPod{moved}, KindClassic, ModeDFU,
			ErrOtherIPod, "on USB port 1-3, not on port 1-2, where the iPod was"},
		{"DFU entry: another Classic in disk mode", inDisk, []AttachedIPod{otherDisk}, KindClassic, ModeDFU,
			ErrOtherIPod, "a different iPod (iPod classic 000A27001111AAAA) appeared: reconnect iPod classic 000A270021414D71"},
		{"DFU entry: a second iPod appears", inDisk, []AttachedIPod{classicDFU, video}, KindClassic, ModeDFU,
			ErrSeveralIPods, "2 iPods"},
		{"disk mode: same serial", inDisk, []AttachedIPod{classicDisk}, KindClassic, ModeDisk, nil, ""},
		{"disk mode: same serial, other case", inDisk, []AttachedIPod{lower}, KindClassic, ModeDisk, nil, ""},
		{"disk mode: same serial, other port", inDisk, []AttachedIPod{func() AttachedIPod {
			p := classicDisk
			p.Port = "2-1"
			return p
		}()}, KindClassic, ModeDisk, nil, ""},
		{"disk mode: different serial", inDisk, []AttachedIPod{otherDisk}, KindClassic, ModeDisk, ErrOtherIPod,
			"a different iPod (iPod classic 000A27001111AAAA) appeared"},
		{"disk mode: serial unknown (Windows)", inDisk, []AttachedIPod{{Kind: KindClassic, Mode: ModeDisk}},
			KindClassic, ModeDisk, nil, ""},
		{"disk mode: first after DFU binds", inDFUOnly, []AttachedIPod{classicDisk}, KindClassic, ModeDisk, nil, ""},
		{"disk mode: a 5.5G instead", inDisk, []AttachedIPod{video}, KindClassic, ModeDisk, ErrOtherIPod,
			"a different iPod (iPod with video 000A2700150A0CFA) appeared: reconnect iPod classic 000A270021414D71"},
		{"disk mode: still in DFU", inDFUOnly, []AttachedIPod{classicDFU}, KindClassic, ModeDisk, ErrNotAttached, ""},
		{"restart: a second iPod appears", inDisk, []AttachedIPod{classicDisk, otherDisk}, KindClassic, ModeDisk,
			ErrSeveralIPods, "2 iPods"},
		{"5.5G eject and return: same", &Binding{Kind: KindVideo, Serial: video.Serial}, []AttachedIPod{video},
			KindVideo, ModeDisk, nil, ""},
		{"5.5G return: a Classic instead", &Binding{Kind: KindVideo, Serial: video.Serial},
			[]AttachedIPod{classicDisk}, KindVideo, ModeDisk, ErrOtherIPod, "reconnect iPod with video 000A2700150A0CFA"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var before Binding
			if c.b != nil {
				before = *c.b
			}
			_, err := c.b.Check(c.list, c.kind, c.mode)
			switch {
			case c.want == nil && err != nil:
				t.Fatalf("got %v", err)
			case c.want != nil && !errors.Is(err, c.want):
				t.Fatalf("want %v, got %v", c.want, err)
			case c.msg != "" && !strings.Contains(err.Error(), c.msg):
				t.Fatalf("want %q in %q", c.msg, err)
			}
			if c.b != nil && *c.b != before {
				t.Fatalf("Check changed the binding: %+v", *c.b)
			}
		})
	}
}

func TestBindAndCheckInfo(t *testing.T) {
	b := &Binding{Kind: KindClassic}
	b.Bind(classicDFU) // DFU: the port only
	if b.Serial != "" || b.Port != "1-2" {
		t.Fatalf("after DFU: %+v", b)
	}
	b.Bind(AttachedIPod{Kind: KindClassic, Mode: ModeDisk, Serial: "000a270021414d71", Port: "1-4"})
	if b.Serial != "000A270021414D71" || b.Port != "1-4" {
		t.Fatalf("after disk mode: %+v", b)
	}
	info := DeviceInfo{FireWireGUID: "000A270021414D71", UpdaterFamilyID: 35}
	if err := b.CheckInfo(info); err != nil {
		t.Fatal(err)
	}
	info.FireWireGUID = "000A27001111AAAA"
	err := b.CheckInfo(info)
	if !errors.Is(err, ErrOtherIPod) || !strings.Contains(err.Error(),
		"a different iPod (iPod classic 000A27001111AAAA) appeared: reconnect iPod classic 000A270021414D71") {
		t.Fatalf("got %v", err)
	}
	// Not known yet (Windows: no USB serial): the GUID binds.
	b = &Binding{}
	if err := b.CheckInfo(DeviceInfo{FireWireGUID: "000A2700150A0CFA", UpdaterFamilyID: 25}); err != nil ||
		b.Serial != "000A2700150A0CFA" || b.Kind != KindVideo {
		t.Fatalf("%v: %+v", err, b)
	}
	if err := b.CheckInfo(DeviceInfo{}); err != nil { // nothing reported: nothing to compare
		t.Fatal(err)
	}
}

// TestWaitIPod: the device layer's waits, as the bus changes under them.
func TestWaitIPod(t *testing.T) {
	saved, savedPoll := attachedIPods, waitPoll
	t.Cleanup(func() { attachedIPods, waitPoll = saved, savedPoll })
	waitPoll = time.Millisecond
	script := func(steps ...[]AttachedIPod) {
		n := 0
		attachedIPods = func() ([]AttachedIPod, bool) {
			s := steps[min(n, len(steps)-1)]
			n++
			return s, true
		}
	}
	bound := func() *Binding { return &Binding{Kind: KindClassic, Serial: classicDisk.Serial, Port: "1-2"} }
	moved := classicDFU
	moved.Port = "1-5"
	cases := []struct {
		name  string
		steps [][]AttachedIPod
		mode  string
		want  error
	}{
		{"enters DFU on its port", [][]AttachedIPod{{classicDisk}, nil, {classicDFU}}, ModeDFU, nil},
		{"enters DFU on another port", [][]AttachedIPod{{classicDisk}, nil, {moved}}, ModeDFU, ErrOtherIPod},
		{"a second iPod appears while waiting", [][]AttachedIPod{{classicDisk}, {classicDisk, video}}, ModeDFU, ErrSeveralIPods},
		{"only another iPod is there", [][]AttachedIPod{nil, {video}}, ModeDFU, ErrOtherIPod},
		{"comes back in disk mode", [][]AttachedIPod{{classicDFU}, nil, {classicDisk}}, ModeDisk, nil},
		{"another iPod comes back", [][]AttachedIPod{{classicDFU}, nil, {otherDisk}}, ModeDisk, ErrOtherIPod},
		{"never comes back", [][]AttachedIPod{nil}, ModeDisk, ErrNotAttached},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			script(c.steps...)
			p, known, err := waitIPod(bound(), KindClassic, c.mode, time.Now().Add(50*time.Millisecond))
			if !known {
				t.Fatal("not known")
			}
			if c.want == nil && (err != nil || p.Mode != c.mode) {
				t.Fatalf("got %+v, %v", p, err)
			}
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("want %v, got %v", c.want, err)
			}
		})
	}
	attachedIPods = func() ([]AttachedIPod, bool) { return nil, false }
	if _, known, err := waitIPod(bound(), KindClassic, ModeDFU, time.Now()); known || err != nil {
		t.Fatalf("a system that can't list iPods: %v, %v", known, err)
	}
}

// TestWaitDFUReentryRefusesTwoIPods: a second iPod plugged in while the
// first is taken out of haxed DFU stops the wait at once.
func TestWaitDFUReentryRefusesTwoIPods(t *testing.T) {
	saved := attachedIPods
	t.Cleanup(func() { attachedIPods = saved })
	attachedIPods = func() ([]AttachedIPod, bool) { return []AttachedIPod{classicDFU, video}, true }
	b := &Binding{Kind: KindClassic, Serial: classicDisk.Serial, Port: "1-2"}
	if _, err := WaitDFUReentry(time.Second, b); !errors.Is(err, ErrSeveralIPods) {
		t.Fatalf("got %v", err)
	}
}

// TestWaitDiskStopsInDFU: a wait for disk mode that may stop in DFU
// (Device.StopInDFU) ends as soon as the lone iPod is seen in DFU mode,
// while it waits and while it settles, and binds the port it was seen on in
// disk mode; without it, DFU is just "not there yet".
func TestWaitDiskStopsInDFU(t *testing.T) {
	saved, savedPoll := attachedIPods, waitPoll
	t.Cleanup(func() { attachedIPods, waitPoll = saved, savedPoll })
	waitPoll = time.Millisecond
	script := func(steps ...[]AttachedIPod) {
		n := 0
		attachedIPods = func() ([]AttachedIPod, bool) {
			s := steps[min(n, len(steps)-1)]
			n++
			return s, true
		}
	}
	soon := func() time.Time { return time.Now().Add(50 * time.Millisecond) }

	script(nil, []AttachedIPod{classicDFU})
	if _, _, err := waitIPodOrDFU(&Binding{}, KindClassic, ModeDisk, soon(), true); !errors.Is(err, ErrInDFU) {
		t.Fatalf("DFU while waiting for disk mode: %v", err)
	}
	script(nil, []AttachedIPod{classicDFU})
	if _, _, err := waitIPodOrDFU(&Binding{}, KindClassic, ModeDisk, soon(), false); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("without stopDFU: %v", err)
	}
	// Two iPods, one of them in DFU: the one-iPod refusal, not DFU.
	script([]AttachedIPod{classicDFU, video})
	if _, _, err := waitIPodOrDFU(&Binding{}, KindClassic, ModeDisk, soon(), true); !errors.Is(err, ErrSeveralIPods) {
		t.Fatalf("two iPods: %v", err)
	}

	// While it settles.
	script([]AttachedIPod{classicDisk}, nil, []AttachedIPod{classicDFU})
	b := &Binding{Kind: KindClassic}
	d := &Device{StopInDFU: true, Bound: b}
	start := time.Now()
	if err := d.settle(10*time.Second, b, classicDisk, true); !errors.Is(err, ErrInDFU) {
		t.Fatalf("settle: %v", err)
	}
	if time.Since(start) > 5*time.Second || b.Port != classicDisk.Port {
		t.Fatalf("settle took %s, bound %+v", time.Since(start), b)
	}
	script([]AttachedIPod{classicDisk})
	if err := d.settle(20*time.Millisecond, b, classicDisk, true); err != nil {
		t.Fatalf("settle in disk mode: %v", err)
	}
}

// TestTimeoutsWrapErrTimedOut: the waits' timeouts can be told apart (and
// worded for people) by front ends.
func TestTimeoutsWrapErrTimedOut(t *testing.T) {
	err := lateError("WaitDFU: no iPod in DFU (%04x:%04x) after %s", USBVendorID, USBProductDFU, time.Minute)
	if !errors.Is(err, ErrTimedOut) || err.Error() != "WaitDFU: no iPod in DFU (05ac:1223) after 1m0s" {
		t.Fatalf("%v", err)
	}
}
