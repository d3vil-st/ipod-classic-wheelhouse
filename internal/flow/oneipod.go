// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// One iPod at a time (device.Binding). Every flow that writes refuses to
// start while more than one iPod is connected, of any kind; binds itself
// to the iPod it starts with; checks at every reconnect (the device
// layer's waits) that it is still the only iPod and the same one; checks
// the FireWire GUID each disk-mode connection reports (device.Device.
// Identify; readRestarted for the SCSI layer's read); and looks once more
// right before each write (recheck).

// listIPods lists the iPods on the bus (device.AttachedIPods); tests fake
// it.
var listIPods = device.AttachedIPods

// onlyOneIPod is the start of a flow: more than one iPod connected refuses
// it. For the iPod classic's flows (classic), a lone iPod with video is
// refused too, saying what it is.
func onlyOneIPod(classic bool) error {
	list, ok := listIPods()
	if !ok {
		return nil
	}
	if err := device.SeveralIPods(list); err != nil {
		return err
	}
	if classic && len(list) == 1 && list[0].Kind == device.KindVideo {
		return errVideoConnected()
	}
	return nil
}

// recheck is the last look before a write: the bound iPod must still be
// the only one connected (and, in disk mode, the same serial). The open
// connection is the bound iPod's; an iPod that left meanwhile is the
// write's own error. Callers say what was not written.
func recheck(b *device.Binding, kind, mode string) error {
	list, ok := listIPods()
	if !ok {
		return nil
	}
	if _, err := b.Check(list, kind, mode); err != nil && !errors.Is(err, device.ErrNotAttached) {
		return err
	}
	return nil
}

// AttachedJSON is one connected iPod as `status --json` and `identify
// --json` report it.
type AttachedJSON struct {
	Kind   string `json:"kind"`   // "iPod classic", "iPod with video", "" (unknown)
	Mode   string `json:"mode"`   // "disk", "dfu" or "wtf" (Apple's recovery loader)
	Serial string `json:"serial"` // the USB serial (FireWire GUID) in disk mode; "" if unknown
	Port   string `json:"port,omitempty"`
}

// Attached lists the connected iPods for front ends, and the refusal
// while there is more than one ("" otherwise).
func Attached() ([]AttachedJSON, string) {
	list, _ := listIPods()
	return attachedOf(list)
}

func attachedOf(list []device.AttachedIPod) ([]AttachedJSON, string) {
	out := make([]AttachedJSON, len(list))
	for i, p := range list {
		out[i] = AttachedJSON{Kind: p.Kind, Mode: p.Mode, Serial: p.Serial, Port: p.Port}
		if device.NoSerial(p.Mode) {
			out[i].Serial = "" // the boot ROM's, never the FireWire GUID
		}
	}
	msg := ""
	if err := device.SeveralIPods(list); err != nil {
		msg = upperFirst(err.Error()) + "."
	}
	return out, msg
}

// modeName names an AttachedIPod mode for people.
func modeName(mode string) string {
	switch mode {
	case device.ModeDFU:
		return "DFU mode"
	case device.ModeWTF:
		return "recovery (WTF) mode"
	}
	return "disk mode"
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	if c := s[0]; c >= 'a' && c <= 'z' {
		return string(c-'a'+'A') + s[1:]
	}
	return s
}

// SeveralJSON is `identify --json` with more than one iPod connected:
// Error is the refusal every write gives meanwhile, IPods each iPod with
// what the system's SCSI layer shows of it (IPod), or why nothing (Error).
// With one iPod, `identify --json` prints its DeviceJSON as ever.
type SeveralJSON struct {
	Error string           `json:"error"`
	IPods []AttachedDetail `json:"ipods"`
}

// AttachedDetail is one of several connected iPods.
type AttachedDetail struct {
	AttachedJSON
	IPod  *DeviceJSON `json:"ipod,omitempty"`
	Error string      `json:"error,omitempty"`
}

// IdentifyJSON is `identify --json`: the iPod's DeviceJSON, read through
// the system's SCSI layer (never by taking over USB), or {"error": ...};
// with more than one iPod connected, a SeveralJSON. err is non-nil when
// the result is an error (the command exits 1).
func IdentifyJSON() (any, error) {
	list, known := listIPods()
	if !known || len(list) < 2 {
		info, _, err := ReadIPodInfo()
		if err != nil {
			return map[string]string{"error": err.Error()}, err
		}
		return DeviceToJSON(info), nil
	}
	attached, msg := attachedOf(list)
	out := SeveralJSON{Error: msg, IPods: make([]AttachedDetail, len(list))}
	var infos []device.DeviceInfo
	var readErr error
	for _, node := range findIPodSGs() {
		info, _, err := readSysInfoSG(node)
		if err != nil {
			readErr = err
			continue
		}
		infos = append(infos, info)
	}
	for i, p := range list {
		out.IPods[i].AttachedJSON = attached[i]
		switch {
		case device.NoSerial(p.Mode):
			out.IPods[i].Error = "its model can't be read in " + modeName(p.Mode)
			continue
		case p.Serial != "":
			for _, info := range infos {
				if device.SameSerial(info.FireWireGUID, p.Serial) {
					d := DeviceToJSON(info)
					out.IPods[i].IPod = &d
				}
			}
		}
		if out.IPods[i].IPod == nil {
			out.IPods[i].Error = "its details can't be read: its disk isn't attached to the system"
			if readErr != nil {
				out.IPods[i].Error = "its details can't be read: " + readErr.Error()
			}
		}
	}
	return out, device.SeveralIPods(list)
}
