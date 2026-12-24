// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"strconv"
	"strings"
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
`

// runRemote is `wheelhouse remote`.
func runRemote(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(remoteUsage)
		return nil
	}
	what, args := args[0], args[1:]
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
	if what != "info" && what != "shot" && what != "key" && what != "wheel" {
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
