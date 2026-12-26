// SPDX-License-Identifier: GPL-3.0-or-later

package remote

// Key is a key of the iPod Screen window. The arrows move through the
// iPod's menus; they are not the click wheel's buttons as it lies.
type Key int

const (
	KeyUp Key = iota + 1
	KeyDown
	KeyLeft
	KeyRight
	KeyEnter
	KeyEscape // and Backspace
	KeySpace
	KeyPageUp
	KeyPageDown
)

// PageRows is how many rows Page Up and Page Down move: a screen of a list.
const PageRows = 8

// KeyRows is how many rows a key moves (0: it is a button's), again for
// each of its auto-repeats.
func KeyRows(k Key) int {
	switch k {
	case KeyUp:
		return -1
	case KeyDown:
		return 1
	case KeyPageUp:
		return -PageRows
	case KeyPageDown:
		return PageRows
	}
	return 0
}

// KeyButton is the button a key holds down (""  for none). ctrl: with Ctrl
// (Command on a Mac), which makes Left and Right the track buttons.
func KeyButton(k Key, ctrl bool) string {
	switch {
	case ctrl && k == KeyLeft:
		return "previous"
	case ctrl && k == KeyRight:
		return "next"
	}
	return map[Key]string{KeyLeft: "menu", KeyEscape: "menu", KeyRight: "select", KeyEnter: "select",
		KeySpace: "play"}[k]
}

// Help is what the window's "?" shows: pairs of what to do and how, in two
// groups. Ctrl and Enter are the system's names for the keys.
type Help struct {
	Title string
	Rows  [][2]string
}

// Controls is the window's help, with this system's names for its keys and
// for a touchpad.
func Controls(ctrl, enter, touchpad string) []Help {
	return []Help{
		{"Mouse or " + touchpad, [][2]string{
			{"Move, or change the volume", "Scroll, or drag the ring or the screen"},
			{"Press a button", "Click it"},
		}},
		{"Keyboard", [][2]string{
			{"Move, or change the volume", "↑  ↓"},
			{"Open", "→  or  " + enter},
			{"Back", "←  or  Esc"},
			{"Play or pause", "Space"},
			{"Previous, next track", ctrl + " ←  →"},
		}},
	}
}
