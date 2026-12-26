// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
)

const remoteUsage = `usage: wheelhouse remote <command>

The iPod's screen and buttons over USB: an iPod classic with the Screen
sharing plugin (remote) and Settings > USB Mode on Screen Sharing (from the
next time the cable goes in). The iPod is then no disk but a USB device of its
own, and stays in its menus.

  info                    what the iPod says about itself
  shot out.png [--scale n]  the screen as a picture (n: pixels for each of
                          the iPod's, default 2)
  key <button>...         press buttons: menu, select, play, next, previous,
                          or a key code in hex [--hold seconds] [--gap seconds]
  wheel <steps>...        turn the click wheel (96 steps a turn; 4 move a list
                          one row; negative: back) [--gap seconds]
  serve --json [--demo]   for the apps' iPod Screen: the screen as JSON lines,
                          buttons and wheel from stdin
`

// runRemote is `wheelhouse remote`.
func runRemote(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(remoteUsage)
		return nil
	}
	what, args := args[0], args[1:]
	if what == "serve" {
		return remoteServe(args)
	}
	fs := flag.NewFlagSet("remote "+what, flag.ExitOnError)
	scale := fs.Int("scale", 2, "shot: the picture's pixels for each of the iPod's")
	hold := fs.Float64("hold", 0, "key: hold each button down this long (seconds)")
	gap := fs.Float64("gap", 0.4, "key, wheel: seconds between two")
	// Flags may follow the arguments: `shot out.png --scale 3`; a negative
	// number is an argument (`wheel -8`: the wheel turned back), not a flag.
	var positional []string
	for len(args) > 0 {
		if _, err := strconv.Atoi(args[0]); err == nil && strings.HasPrefix(args[0], "-") {
			positional, args = append(positional, args[0]), args[1:]
			continue
		}
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if what != "info" && what != "shot" && what != "key" && what != "wheel" { // (serve: above)
		return fmt.Errorf("unknown remote command %q\n%s", what, remoteUsage)
	}
	elevate(false) // the iPod's USB device
	dev, err := device.OpenRemote(10 * time.Second)
	if err != nil {
		return err
	}
	defer dev.Close()
	c := remote.New(dev, dev.In, dev.Out)
	pause := func() { time.Sleep(time.Duration(*gap * float64(time.Second))) }
	switch what {
	case "info":
		info, err := c.Info()
		if err != nil {
			return err
		}
		fmt.Printf("protocol %d, screen %dx%d, frame state %#08x, clock %d µs\n",
			info.Version, info.Columns, info.Rows, info.State, info.Usec)
		f, err := c.Frame()
		if err != nil {
			return err
		}
		fmt.Printf("background #%06x, %d layers\n", f.Background, len(f.Layers))
		for i, l := range f.Layers {
			kind := map[uint8]string{remote.KindPixels: "pixels", remote.KindVideo: "video"}[l.Kind]
			fmt.Printf("  %d: %s, format %d, blend %d (alpha %d), %dx%d at (%d, %d)\n",
				i, kind, l.Format, l.Blend, l.Alpha, l.Columns, l.Rows, l.X, l.Y)
		}
	case "shot":
		if len(positional) != 1 {
			return fmt.Errorf("usage: wheelhouse remote shot out.png [--scale n]")
		}
		s, err := remote.NewScreen(c)
		if err != nil {
			return err
		}
		img, err := s.Picture()
		if err != nil {
			return err
		}
		out, err := os.Create(positional[0])
		if err != nil {
			return err
		}
		if err := png.Encode(out, scaleUp(img, *scale)); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		fmt.Printf("%s: %dx%d\n", positional[0], s.Columns**scale, s.Rows**scale)
	case "key":
		if len(positional) == 0 {
			return fmt.Errorf("usage: wheelhouse remote key <button>... (menu, select, play, next, previous, or hex)")
		}
		for i, name := range positional {
			code, ok := remote.Buttons[strings.ToLower(name)]
			if !ok {
				v, err := strconv.ParseUint(name, 16, 8)
				if err != nil {
					return fmt.Errorf("no button %q (menu, select, play, next, previous, or a key code in hex)", name)
				}
				code = uint32(v)
			}
			if i > 0 {
				pause()
			}
			if *hold > 0 {
				if err := c.Input(remote.InputDown, int32(code)); err != nil {
					return err
				}
				time.Sleep(time.Duration(*hold * float64(time.Second)))
				err = c.Input(remote.InputUp, int32(code))
			} else {
				err = c.Input(remote.InputPress, int32(code))
			}
			if err != nil {
				return err
			}
		}
	case "wheel":
		if len(positional) == 0 {
			return fmt.Errorf("usage: wheelhouse remote wheel <steps>... (96 a turn)")
		}
		for i, arg := range positional {
			steps, err := strconv.Atoi(arg)
			if err != nil {
				return fmt.Errorf("wheel: %q is not a number of steps", arg)
			}
			if i > 0 {
				pause()
			}
			if err := c.Wheel(steps); err != nil {
				return err
			}
		}
	}
	return nil
}

// scaleUp makes each pixel n wide and high.
func scaleUp(img *image.RGBA, n int) image.Image {
	if n <= 1 {
		return img
	}
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*n, b.Dy()*n))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			copy(out.Pix[y*out.Stride+4*x:][:4], img.Pix[(y/n)*img.Stride+4*(x/n):][:4])
		}
	}
	return out
}

// remoteServe is `wheelhouse remote serve --json`, a front end's screen
// window (the macOS app's iPod Screen): the iPod's screen as JSON lines on
// stdout, a session's (remote.Session, the GTK and Win32 windows' too),
//
//	{"event":"state","screen":"No iPod connected\n…","caption":"","access":false}
//	{"event":"frame","columns":320,"rows":240,"png":"<base64>"}
//
// and its buttons and wheel as lines on stdin: "down select", "up select"
// (menu, play, previous, next, select), "wheel 4" (steps, 96 a turn, 4 a
// row; negative: back), "rows -1" (the Up key: a row up, or louder). It stops at the end of stdin. It opens the iPod only in
// Screen Sharing (device.OpenScreenSharing), never as a disk, so it needs
// no administrator rights. --demo: the pretend iPod.
func remoteServe(args []string) error {
	fs := flag.NewFlagSet("remote serve", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "required: JSON lines for a front end")
	demo := fs.Bool("demo", false, "a pretend iPod (the apps' demo mode)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*jsonOut {
		return fmt.Errorf("usage: wheelhouse remote serve --json [--demo]")
	}
	var mu sync.Mutex
	enc := json.NewEncoder(os.Stdout)
	emit := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(v)
	}
	events, stop := make(chan remote.Event, 256), make(chan struct{})
	go func() {
		defer close(stop)
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			if e, ok := parseRemoteInput(sc.Text()); ok {
				select {
				case events <- e:
				default: // the iPod is behind: drop it
				}
			}
		}
	}()
	screenSession(*demo, func(img *image.RGBA) {
		var b bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
			return
		}
		emit(map[string]any{"event": "frame", "columns": img.Rect.Dx(), "rows": img.Rect.Dy(),
			"png": base64.StdEncoding.EncodeToString(b.Bytes())})
	}, func(screen, caption string, needsAccess bool) {
		emit(map[string]any{"event": "state", "screen": screen, "caption": caption, "access": needsAccess})
	}).Run(events, stop)
	return nil
}

// screenSession is a session with the iPod in Screen Sharing, or with the
// demo's pretend one.
func screenSession(demo bool, show func(*image.RGBA), say func(screen, caption string, needsAccess bool)) remote.Session {
	return remote.Session{
		Open: func() (remote.Device, uint8, uint8, error) {
			if demo {
				return remote.NewDemo(), remote.DemoIn, remote.DemoOut, nil
			}
			d, err := device.OpenScreenSharing()
			if err != nil {
				return nil, 0, 0, err
			}
			return d, d.In, d.Out, nil
		},
		Show:   show,
		Say:    say,
		Advice: func(err error) (string, string, bool) { return device.ScreenAdvice(err, false) },
	}
}

// parseRemoteInput reads one of remote serve's input lines.
func parseRemoteInput(line string) (remote.Event, bool) {
	f := strings.Fields(line)
	if len(f) != 2 {
		return remote.Event{}, false
	}
	switch f[0] {
	case "down", "up":
		if _, ok := remote.Buttons[f[1]]; ok {
			return remote.Event{Button: f[1], Down: f[0] == "down"}, true
		}
	case "wheel", "rows": // rows: the Up and Down keys'
		if n, err := strconv.Atoi(f[1]); err == nil && n != 0 {
			if f[0] == "rows" {
				return remote.Event{Steps: n * remote.WheelStep, Keys: true}, true
			}
			return remote.Event{Steps: n}, true
		}
	}
	return remote.Event{}, false
}
