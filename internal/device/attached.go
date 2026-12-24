// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// One iPod at a time. wheelhouse refuses to write while more than one iPod
// is connected, of any kind it knows (AttachedIPods), and binds each run to
// the iPod it starts with (Binding): at every reconnect (DFU entry, the
// re-entry after the decrypt, the restart into Apple's firmware, disk
// mode, the restart after the flash) it checks that the iPod is still the
// only one, and the same one: in disk mode by its USB serial number (the
// FireWire GUID, which SysInfoExtended reports too); in DFU mode, where the
// boot ROM gives no such serial, by the USB port it is on.

// The kinds and modes AttachedIPod reports.
const (
	KindClassic = "iPod classic"    // 05ac:1261 in disk mode, 05ac:1223 in DFU, 05ac:124x in WTF
	KindVideo   = "iPod with video" // 05ac:1209 (5G/5.5G; it has no DFU mode)
	// KindNano3G is only ever seen in Apple's WTF recovery mode (05ac:1242):
	// in DFU it shares the Classic's 05ac:1223, and only the recovery
	// loader tells them apart. wheelhouse refuses it.
	KindNano3G = "iPod nano (3rd generation)"

	ModeDisk = "disk"
	ModeDFU  = "dfu"
	// ModeWTF is Apple's recovery loader ("WTF"), which a restore from DFU
	// sends the iPod (wtf.go). Like DFU it runs from RAM and has no serial
	// number: the iPod is told by its USB port.
	ModeWTF = "wtf"
)

// ipodPIDs are the USB product IDs of every iPod wheelhouse knows.
var ipodPIDs = map[uint16]struct{ kind, mode string }{
	USBMSProductID:     {KindClassic, ModeDisk},
	USBProductDFU:      {KindClassic, ModeDFU},
	IPodVideoProductID: {KindVideo, ModeDisk},
	USBProductWTF6G:    {KindClassic, ModeWTF},
	USBProductWTF2008:  {KindClassic, ModeWTF},
	USBProductWTF2009:  {KindClassic, ModeWTF},
	USBProductWTF205:   {KindClassic, ModeWTF},
	USBProductWTFNano3: {KindNano3G, ModeWTF},
}

// Without VideoSupport the iPod with video is no iPod wheelhouse knows.
func init() {
	if !VideoSupport {
		delete(ipodPIDs, IPodVideoProductID)
	}
}

// NoSerial reports whether an iPod in mode has no serial number to tell it
// by (DFU and WTF: the boot ROM's and the recovery loader's, never the
// FireWire GUID), so it is told by its USB port.
func NoSerial(mode string) bool { return mode == ModeDFU || mode == ModeWTF }

// AttachedIPod is one iPod on the USB bus, as the bus describes it:
// nothing is claimed to tell.
type AttachedIPod struct {
	Kind string `json:"kind"` // KindClassic, KindVideo, or "" (an iPod disk of unknown kind, Windows without libusb)
	Mode string `json:"mode"` // ModeDisk or ModeDFU
	// Serial is the USB serial number: in disk mode the FireWire GUID
	// ("000A270021414D71"); "" when it can't be read (Windows, where the
	// system's storage driver owns the iPod), and never compared in DFU.
	Serial string `json:"serial"`
	// Port is the USB port path, as Linux's sysfs names it ("1-2",
	// "3-1.4": bus, then the port on each hub); "" when unknown.
	Port string `json:"port,omitempty"`
	PID  uint16 `json:"-"`
}

// String names the iPod for people: "iPod classic 000A270021414D71",
// "iPod classic in DFU mode".
func (p AttachedIPod) String() string {
	kind := p.Kind
	if kind == "" {
		kind = "iPod"
	}
	switch {
	case p.Mode == ModeDFU:
		return kind + " in DFU mode"
	case p.Mode == ModeWTF:
		return kind + " in recovery (WTF) mode"
	case p.Serial != "":
		return kind + " " + p.Serial
	}
	return kind
}

// attachedIPods lists the iPods on the bus (each system's attachedOnBus,
// sorted by port); tests replace it.
var attachedIPods = func() ([]AttachedIPod, bool) {
	list, ok := attachedOnBus()
	sort.SliceStable(list, func(i, j int) bool { return list[i].Port < list[j].Port })
	return list, ok
}

// AttachedIPods lists every iPod on the USB bus, in any mode, from what
// the bus reports (Linux: sysfs, no access to the iPods needed; elsewhere
// libusb's device list). ok is false when this system can't tell (no
// libusb): the checks that depend on it are skipped then.
func AttachedIPods() ([]AttachedIPod, bool) { return attachedIPods() }

// ErrSeveralIPods is wrapped by every refusal because more than one iPod
// is connected (SeveralIPodsError).
var ErrSeveralIPods = errors.New("more than one iPod is connected")

// SeveralIPodsError is the refusal while more than one iPod is connected.
type SeveralIPodsError struct{ IPods []AttachedIPod }

func (e *SeveralIPodsError) Error() string {
	names := make([]string, len(e.IPods))
	for i, p := range e.IPods {
		names[i] = p.String()
	}
	return fmt.Sprintf("%d iPods are connected (%s): unplug all but the one to work on",
		len(e.IPods), strings.Join(names, ", "))
}

func (e *SeveralIPodsError) Unwrap() error { return ErrSeveralIPods }

// SeveralIPods is the refusal for list, or nil when it holds at most one
// iPod.
func SeveralIPods(list []AttachedIPod) error {
	if len(list) > 1 {
		return &SeveralIPodsError{IPods: list}
	}
	return nil
}

// ErrOtherIPod is wrapped by every refusal because the iPod found at a
// reconnect isn't (or can't be told to be) the one the run started with.
var ErrOtherIPod = errors.New("not the iPod this run started with")

// OtherIPodError: at a reconnect, another iPod than the bound one.
type OtherIPodError struct {
	Found AttachedIPod
	Want  Binding
	// WasPort: the DFU iPod is on another USB port (Found.Port) than the
	// bound iPod was (WasPort); in DFU that is all there is to tell by.
	WasPort string
}

func (e *OtherIPodError) Error() string {
	if e.WasPort != "" {
		who := "the iPod"
		if e.Want.Serial != "" {
			who = e.Want.String()
		}
		mode := "DFU mode"
		if e.Found.Mode == ModeWTF {
			mode = "recovery (WTF) mode"
		}
		return fmt.Sprintf("the iPod in %s is on USB port %s, not on port %s, where %s was: "+
			"in %s wheelhouse can only tell an iPod by its port, so it stops rather than "+
			"guess; plug the iPod into the port it was on and run again", mode, e.Found.Port,
			e.WasPort, who, mode)
	}
	return fmt.Sprintf("a different iPod (%s) appeared: reconnect %s", e.Found, e.Want)
}

func (e *OtherIPodError) Unwrap() error { return ErrOtherIPod }

// ErrNotAttached is Binding.Check's "not there (yet)": no iPod, or the one
// there is not in the mode (or of the kind) waited for. Waits keep
// waiting on it.
var ErrNotAttached = errors.New("the iPod is not connected in that mode")

// Binding is the iPod one run works on, filled in as the run sees it:
// its kind, its serial (the FireWire GUID; from its first time in disk
// mode) and the USB port it was last seen on. The zero Binding is bound to
// nothing yet, but still refuses more than one iPod.
type Binding struct {
	Kind   string
	Serial string
	Port   string
}

// String names the bound iPod: "iPod classic 000A270021414D71", or,
// before its serial is known, "the iPod in DFU mode on USB port 1-2".
func (b Binding) String() string {
	kind := b.Kind
	if kind == "" {
		kind = "iPod"
	}
	switch {
	case b.Serial != "":
		return kind + " " + b.Serial
	case b.Port != "":
		return "the " + kind + " on USB port " + b.Port
	}
	return "the " + kind + " this run started with"
}

// SameSerial compares two USB serials / FireWire GUIDs.
func SameSerial(a, b string) bool { return normalSerial(a) == normalSerial(b) }

func normalSerial(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	return strings.TrimPrefix(s, "0X")
}

// Check finds the bound iPod in list, waited for as kind in mode:
//
//   - more than one iPod attached: SeveralIPodsError, whatever their modes;
//   - none, or the one attached not yet in mode (or of another kind before
//     the run knows which iPod it is): ErrNotAttached;
//   - one of another kind, or in disk mode with another serial than the
//     bound one: OtherIPodError;
//   - waited for in DFU or WTF (NoSerial) on another USB port than the
//     bound iPod was last seen on: OtherIPodError (WasPort).
//
// A nil or zero Binding checks only that there is one iPod. Check doesn't
// change b: Bind does, once the iPod is opened.
func (b *Binding) Check(list []AttachedIPod, kind, mode string) (AttachedIPod, error) {
	if err := SeveralIPods(list); err != nil {
		return AttachedIPod{}, err
	}
	if len(list) == 0 {
		return AttachedIPod{}, ErrNotAttached
	}
	p := list[0]
	var want Binding
	if b != nil {
		want = *b
	}
	bound := want.Serial != "" || want.Port != ""
	if want.Kind != "" && kind == "" {
		kind = want.Kind
	}
	if kind != "" && p.Kind != "" && p.Kind != kind {
		if bound {
			return p, &OtherIPodError{Found: p, Want: want}
		}
		return p, ErrNotAttached // the caller says what the lone iPod is
	}
	// In disk mode an iPod names itself, also while DFU is waited for.
	if p.Mode == ModeDisk && want.Serial != "" && p.Serial != "" && !SameSerial(p.Serial, want.Serial) {
		return p, &OtherIPodError{Found: p, Want: want}
	}
	if p.Mode != mode {
		return p, ErrNotAttached
	}
	if NoSerial(mode) && want.Port != "" && p.Port != "" && p.Port != want.Port {
		return p, &OtherIPodError{Found: p, Want: want, WasPort: want.Port}
	}
	return p, nil
}

// Bind records p (found by Check, and opened) as the run's iPod: its kind,
// port and, in disk mode, its serial.
func (b *Binding) Bind(p AttachedIPod) {
	if b == nil {
		return
	}
	if p.Kind != "" {
		b.Kind = p.Kind
	}
	if p.Port != "" {
		b.Port = p.Port
	}
	if p.Mode == ModeDisk && p.Serial != "" && b.Serial == "" {
		b.Serial = normalSerial(p.Serial)
	}
}

// CheckInfo compares what the iPod reported over the connection just
// opened (its SysInfoExtended's FireWireGUID) with the bound serial, and
// binds it when none is known yet (an install that started in DFU, or a
// system where the USB serial can't be read).
func (b *Binding) CheckInfo(info DeviceInfo) error {
	if b == nil || info.FireWireGUID == "" {
		return nil
	}
	kind := ""
	switch info.Platform() {
	case PlatformClassic:
		kind = KindClassic
	case PlatformPP502x:
		kind = KindVideo
	}
	if b.Serial != "" && !SameSerial(b.Serial, info.FireWireGUID) {
		return &OtherIPodError{Found: AttachedIPod{Kind: kind, Mode: ModeDisk,
			Serial: normalSerial(info.FireWireGUID)}, Want: *b}
	}
	if b.Serial == "" {
		b.Serial = normalSerial(info.FireWireGUID)
	}
	if kind != "" {
		b.Kind = kind
	}
	return nil
}

// ErrInDFU ends a wait for disk mode (Device.StopInDFU) when the iPod is
// seen in DFU mode instead: its user put it into DFU before its model was
// read.
var ErrInDFU = errors.New("the iPod is in DFU mode")

// inDFU reports whether list is one iPod classic, in DFU mode.
func inDFU(list []AttachedIPod) bool {
	return len(list) == 1 && list[0].Mode == ModeDFU && (list[0].Kind == "" || list[0].Kind == KindClassic)
}

// ErrTimedOut is wrapped by a wait for the iPod that ran out of time
// (WaitDFU, WaitDiskMode): it wasn't seen in the mode waited for. The
// message says what was waited for, in the terms of the USB layer (for
// the log); a front end words it for people.
var ErrTimedOut = errors.New("the iPod didn't appear in time")

type timedOut struct{ msg string }

func (e *timedOut) Error() string { return e.msg }
func (e *timedOut) Unwrap() error { return ErrTimedOut }

func lateError(format string, args ...any) error {
	return &timedOut{fmt.Sprintf(format, args...)}
}

// waitPoll is how often waitIPod looks at the bus.
var waitPoll = 250 * time.Millisecond

// waitIPod waits (until deadline) for the bound iPod to be on the bus as
// kind in mode, checked as Binding.Check checks it. known is false when
// this system can't list iPods: the caller then opens by VID/PID, as
// before. A timeout returns ErrNotAttached.
func waitIPod(b *Binding, kind, mode string, deadline time.Time) (p AttachedIPod, known bool, err error) {
	return waitIPodOrDFU(b, kind, mode, deadline, false)
}

// waitIPodOrDFU is waitIPod; with stopDFU, a lone iPod classic seen in DFU
// mode meanwhile ends the wait with ErrInDFU (and that iPod, whose port
// the caller's WaitDFU then checks against the binding).
func waitIPodOrDFU(b *Binding, kind, mode string, deadline time.Time, stopDFU bool) (p AttachedIPod, known bool, err error) {
	for {
		list, ok := attachedIPods()
		if !ok {
			return AttachedIPod{}, false, nil
		}
		p, err := b.Check(list, kind, mode)
		if stopDFU && errors.Is(err, ErrNotAttached) && inDFU(list) {
			return list[0], true, ErrInDFU
		}
		if !errors.Is(err, ErrNotAttached) {
			return p, true, err
		}
		if time.Now().After(deadline) {
			return AttachedIPod{}, true, ErrNotAttached
		}
		if err := sleep(waitPoll); err != nil {
			return AttachedIPod{}, true, err
		}
	}
}
