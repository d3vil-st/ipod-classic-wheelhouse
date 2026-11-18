// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Leftover is something wheelhouse put on this computer.
type Leftover struct {
	What  string // for people: "Downloaded and decrypted firmware, icons"
	Path  string
	Bytes int64 // 0 if unknown or tiny
	Root  bool  // removing it needs the administrator password
}

// Leftovers lists what wheelhouse left on this computer, outside its
// package: its cache (Apple's firmware as downloaded, the firmware the
// iPod decrypted, the GUI's icon), and the udev rule if the user chose
// "always allow". Inside a Flatpak or snap only the sandbox's own cache
// is visible; PackageRemoval says how to remove the rest.
func Leftovers() []Leftover {
	var out []Leftover
	if dir, err := AppCacheDir(); err == nil {
		if size, ok := treeSize(dir); ok {
			out = append(out, Leftover{
				What: "Cache: Apple's firmware as downloaded, the firmware your iPod decrypted, " +
					"which iPods wheelhouse patched, the app icon",
				Path: dir, Bytes: size,
			})
		}
	}
	if Sandbox() == "" && USBRuleInstalled() {
		out = append(out, Leftover{
			What: "udev rule giving your user access to the iPod (\"Always allow\")",
			Path: UdevRulePath, Root: true,
		})
	}
	return out
}

func treeSize(dir string) (int64, bool) {
	if _, err := os.Stat(dir); err != nil {
		return 0, false
	}
	var size int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				size += fi.Size()
			}
		}
		return nil
	})
	return size, true
}

// RemoveLeftovers removes items (from Leftovers). Root items go through
// pkexec, which asks for the administrator password.
func RemoveLeftovers(items []Leftover) error {
	var errs []error
	for _, it := range items {
		var err error
		switch {
		case it.Root:
			err = RemoveUSBRuleWithPrompt()
		default:
			err = os.RemoveAll(it.Path)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", it.Path, err))
		}
	}
	return errors.Join(errs...)
}

// Program is this executable, when deleting it is how wheelhouse is
// uninstalled: a standalone binary, not one a package manager owns (a
// Flatpak, a snap, a distribution package under /usr) and not Windows,
// where a running program can't be deleted (the app's folder goes as a
// whole). ok is false otherwise.
func Program() (path string, ok bool) {
	if Sandbox() != "" || runtime.GOOS == "windows" {
		return "", false
	}
	self, err := os.Executable()
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	for _, managed := range []string{"/usr/", "/app/", "/snap/", "/opt/"} {
		if strings.HasPrefix(self, managed) {
			return "", false
		}
	}
	// Inside a macOS app: the app goes as a whole (to the Trash).
	if strings.Contains(self, ".app/Contents/") {
		return "", false
	}
	return self, true
}

// PackageName names, for people, what owns this copy of wheelhouse when
// PackageRemoval has commands for it: "Flatpak", "snap" or "macOS app".
func PackageName() string {
	switch Sandbox() {
	case "flatpak":
		return "Flatpak"
	case "snap":
		return "snap"
	}
	if runtime.GOOS == "darwin" {
		return "macOS app"
	}
	return ""
}

// PackageRemoval is how to uninstall wheelhouse when a package manager
// owns it (a Flatpak or snap): the commands to run on the host, including
// the udev rule the user may have added by hand. "" for a standalone
// binary.
func PackageRemoval() string {
	switch Sandbox() {
	case "flatpak":
		return "flatpak uninstall --delete-data io.github.d3vil_st.wheelhouse\n" +
			"# only if you added the udev rule:\n" + RemoveAccessSteps()
	case "snap":
		// The snap's service, socket and polkit policy go with it.
		return "sudo snap remove --purge wheelhouse\n"
	}
	if runtime.GOOS == "darwin" {
		if self, err := os.Executable(); err == nil {
			if i := strings.Index(self, ".app/Contents/"); i >= 0 {
				return "# move the app to the Trash:\nrm -rf " + strconv.Quote(self[:i+4]) + "\n"
			}
		}
	}
	return ""
}
