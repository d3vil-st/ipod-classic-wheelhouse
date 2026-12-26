// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/version"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/web"
)

const webUsage = `usage: wheelhouse web [--listen address:port] [--demo]   (or: wheelhouse --serve)

WheelHouse in a browser: the iPod is connected to this computer, the browser
can be on another. It prints the address to open. The address has a key in
it, new at every start; without it the page answers nobody.

  --listen  where to listen (default 127.0.0.1:8470: this computer only).
            0.0.0.0:8470 is for your network, too: the connection isn't
            encrypted, so only on a network you trust.
  --demo    a pretend iPod: nothing is read or written
`

// runWeb is `wheelhouse web`.
func runWeb(args []string) error {
	fs := flag.NewFlagSet("web", flag.ExitOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, webUsage) }
	listen := fs.String("listen", "127.0.0.1:8470", "")
	demo := fs.Bool("demo", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unknown argument %q\n%s", fs.Arg(0), webUsage)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	recipes, _ := bundle.RecipesVersion()
	s := web.New(web.Host{
		Status: func() any { return statusJSON() },
		Identify: func() any {
			if v, err := flow.IdentifyJSON(); err == nil {
				return v
			}
			return nil
		},
		About: map[string]any{"version": version.String(), "recipes_version": recipes,
			"recipes_summary": bundle.RecipesSummary()},
		Features:  flow.Features(),
		Command:   func(args ...string) *exec.Cmd { return exec.Command(self, args...) },
		Firmwares: device.SupportedFirmwares,
		Screen:    webScreen,
		Demo:      *demo,
	})
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	fmt.Println("WheelHouse is at:")
	for _, a := range addresses(l.Addr().(*net.TCPAddr)) {
		fmt.Printf("  http://%s/?key=%s\n", a, s.Key())
	}
	if access := platform.CheckUSBAccess(); !access.OK && !*demo {
		fmt.Println("No USB access:", access.Reason)
	}
	fmt.Println("Ctrl-C stops it.")

	stop := make(chan struct{})
	go s.Watch(stop)
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		<-sig
		// Never while the iPod is being written; a second Ctrl-C changes nothing.
		s.Finish(func() { fmt.Println("Waiting until WheelHouse is done with the iPod…") })
		close(stop)
		srv.Close()
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-ended
	return nil
}

// addresses are what a browser can open for a listener's address: for all
// interfaces, this computer's and each of its own on the network.
func addresses(a *net.TCPAddr) []string {
	port := fmt.Sprint(a.Port)
	if !a.IP.IsUnspecified() {
		return []string{net.JoinHostPort(a.IP.String(), port)}
	}
	out := []string{net.JoinHostPort("127.0.0.1", port)}
	own, _ := net.InterfaceAddrs()
	for _, o := range own {
		if n, ok := o.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			out = append(out, net.JoinHostPort(n.IP.String(), port))
		}
	}
	return out
}

// webScreen is the page's iPod Screen (web.Host.Screen).
func webScreen(lines <-chan string, stop <-chan struct{}, frame func([]byte), say func(string, string)) {
	events := make(chan remote.Event, 256)
	go func() {
		for {
			select {
			case <-stop:
				return
			case l := <-lines:
				if e, ok := parseRemoteInput(l); ok {
					select {
					case events <- e:
					default: // the iPod is behind: drop it
					}
				}
			}
		}
	}()
	screenSession(false, func(img *image.RGBA) {
		var b bytes.Buffer
		if (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img) == nil {
			frame(b.Bytes())
		}
	}, func(screen, caption string, _ bool) { say(screen, caption) }).Run(events, stop)
}
