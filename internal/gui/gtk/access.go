// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/helper"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// How the GUI reaches the iPod. The GUI itself never runs as root.
type accessMode int

const (
	// accessDirect: this user can open the iPod (a udev rule, or the
	// system's own rules for media players).
	accessDirect accessMode = iota
	// accessAsk: through the privileged helper, which asks for the
	// administrator password once per session (pkexec; in the snap, its
	// service and polkit). Nothing on the system changes.
	accessAsk
	// accessManual: neither (a Flatpak, or no pkexec): the user has to
	// give access on the host (accessStepsPage).
	accessManual
)

// errNeedsManualAccess is what the backend returns in accessManual.
var errNeedsManualAccess = errors.New("WheelHouse can't reach the iPod from here")

// currentAccess picks the way in, now (a rule may have been installed).
func currentAccess() accessMode {
	switch platform.Sandbox() {
	case "snap":
		return accessAsk // the snap's service, not a udev rule
	case "flatpak":
		if platform.CheckUSBAccess().OK {
			return accessDirect
		}
		return accessManual
	}
	switch {
	case platform.CheckUSBAccess().OK:
		return accessDirect
	case platform.CanAskForRoot():
		return accessAsk
	}
	return accessManual
}

// canAskForPassword reports whether wheelhouse can ask for the
// administrator password here: the standalone binary with pkexec, or the
// snap (its service, through polkit). A Flatpak can't.
func canAskForPassword() bool {
	return platform.Sandbox() == "snap" || platform.CanAskForRoot()
}

// rootSession is the privileged helper for this GUI session: started on
// the first thing that needs it, closed when the GUI quits.
type rootSession struct {
	mu     sync.Mutex
	client *helper.Client
}

// current is the running session, or nil (never prompts).
func (r *rootSession) current() *helper.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.client
}

// get returns the session, starting it (the password prompt) if needed.
// Call it off the GTK main loop: it waits for the user.
func (r *rootSession) get() (*helper.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil {
		return r.client, nil
	}
	var c *helper.Client
	var err error
	if platform.Sandbox() == "snap" {
		c, err = helper.Dial(helper.SocketPath())
		if errors.Is(err, helper.ErrNoService) {
			// Most likely its interfaces are not connected yet.
			return nil, fmt.Errorf("%w (%v)", errNeedsManualAccess, err)
		}
	} else {
		cache, _ := os.UserCacheDir()
		c, err = helper.StartPkexec(cache)
	}
	if err != nil {
		return nil, err
	}
	r.client = c
	return c, nil
}

// use returns the session for one call; when the helper has died, the
// next call starts a new one.
func (r *rootSession) use(call func(*helper.Client) error) error {
	c, err := r.get()
	if err != nil {
		// No helper (the password prompt was dismissed): nothing ran.
		return flow.WithOutcome(err, false, flow.NothingWritten)
	}
	err = call(c)
	if errors.Is(err, helper.ErrGone) {
		r.close()
	}
	return err
}

func (r *rootSession) close() {
	r.mu.Lock()
	c := r.client
	r.client = nil
	r.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

// realBackend drives the iPod directly when this user can, else through
// the session.
func realBackend(rs *rootSession) backend {
	direct := func() bool { return currentAccess() == accessDirect }
	// Nothing reaches the iPod without access: a flow refused here
	// wrote nothing (flow.Written).
	needed := func() error {
		if currentAccess() == accessManual {
			return flow.WithOutcome(errNeedsManualAccess, false, flow.NothingWritten)
		}
		return nil
	}
	be := backend{
		session: rs,
		present: device.Present,
		several: func() string { _, msg := flow.Attached(); return msg },
		info: func() (device.DeviceInfo, error) {
			if c := rs.current(); c != nil {
				return c.Info()
			}
			if direct() {
				info, _, err := flow.ReadIPodInfo()
				return info, err
			}
			// Don't ask for the password just to show details: the
			// welcome page offers it (ipodDetails.needAccess).
			return device.DeviceInfo{}, os.ErrPermission
		},
		// The model is read through the iPod's disk device where allowed
		// (it stays mounted); else by taking over its USB connection.
		detect: func(ui flow.UI) (info device.DeviceInfo, err error) {
			if direct() && rs.current() == nil {
				ui.Info("Reading the iPod…")
				if info, _, err := flow.ReadIPodInfo(); err == nil {
					ui.Detected(info)
					return info, nil
				}
				ui.Info("Taking over the iPod's USB connection to read the model…")
				return flow.DetectIPod(ui)
			}
			if err := needed(); err != nil {
				return info, err
			}
			err = rs.use(func(c *helper.Client) error {
				ui.Info("Reading the iPod…")
				if info, err = c.Info(); err == nil {
					ui.Detected(info)
					return nil
				}
				ui.Info("Taking over the iPod's USB connection to read the model…")
				info, err = c.Detect(ui)
				return err
			})
			return info, err
		},
		install: func(ui flow.UI, fw, profile, guid string) error {
			if direct() && rs.current() == nil {
				return flow.Run(ui, flow.Options{Firmware: fw, Profile: profile, IPodGUID: guid})
			}
			if err := needed(); err != nil {
				return err
			}
			return rs.use(func(c *helper.Client) error { return c.Install(ui, fw, profile, guid) })
		},
		update: func(ui flow.UI, fw, profile string, freebooted bool) error {
			if direct() && rs.current() == nil {
				return flow.Update(ui, flow.UpdateOptions{Firmware: fw, Profile: profile, Freebooted: freebooted})
			}
			if err := needed(); err != nil {
				return err
			}
			return rs.use(func(c *helper.Client) error { return c.Update(ui, fw, profile, freebooted) })
		},
		// The flow runs here or in the helper: ask both (a stop outside a
		// flow is cleared when the next one starts). The helper reports a
		// refusal while writing in its own event.
		// The iPod with video: in this process, its disk through UDisks2
		// (device.UseUDisksForVideo), never the helper.
		video: func() bool {
			disks, err := device.FindVideoDisks()
			return err == nil && len(disks) > 0
		},
		videoInfo: func() (device.DeviceInfo, error) {
			v, err := device.OpenVideoDisk("")
			if err != nil {
				return device.DeviceInfo{}, err
			}
			return v.SysInfo()
		},
		videoInstall: func(ui flow.UI, profile string, dryRun bool) error {
			return flow.Run(ui, flow.Options{Firmware: device.VideoFirmware, Profile: profile, DryRun: dryRun})
		},
		videoRestore: func(ui flow.UI, dryRun bool) error {
			return flow.Restore(ui, flow.RestoreOptions{Firmware: device.VideoFirmware, DryRun: dryRun})
		},
		abort: func() error {
			if c := rs.current(); c != nil {
				_ = c.Abort()
			}
			return flow.Abort()
		},
		restore: func(ui flow.UI) error {
			if direct() && rs.current() == nil {
				return flow.Restore(ui, flow.RestoreOptions{})
			}
			if err := needed(); err != nil {
				return err
			}
			return rs.use(func(c *helper.Client) error { return c.Restore(ui, "") })
		},
		partition: func(ui flow.UI) error {
			if direct() && rs.current() == nil {
				return flow.CheckPartition(ui, flow.PartitionOptions{})
			}
			if err := needed(); err != nil {
				return err
			}
			return rs.use(func(c *helper.Client) error { return c.Partition(ui) })
		},
	}
	if !device.VideoSupport { // no iPod with video in this build
		be.video, be.videoInfo, be.videoInstall, be.videoRestore = nil, nil, nil, nil
	}
	return be
}
