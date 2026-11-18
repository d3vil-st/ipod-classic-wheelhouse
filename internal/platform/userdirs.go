// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

// Invoker is the person behind a process that runs as root on their
// behalf: through pkexec (PKEXEC_UID) or sudo (SUDO_UID).
type Invoker struct {
	UID, GID int
	Home     string
}

// InvokingUser returns the user wheelhouse runs as root for, if any.
func InvokingUser() (Invoker, bool) {
	if os.Geteuid() != 0 {
		return Invoker{}, false
	}
	for _, env := range []string{"PKEXEC_UID", "SUDO_UID"} {
		id := os.Getenv(env)
		if id == "" || id == "0" {
			continue
		}
		u, err := user.LookupId(id)
		if err != nil {
			continue
		}
		uid, err1 := strconv.Atoi(u.Uid)
		gid, err2 := strconv.Atoi(u.Gid)
		if err1 != nil || err2 != nil || u.HomeDir == "" {
			continue
		}
		return Invoker{UID: uid, GID: gid, Home: u.HomeDir}, true
	}
	return Invoker{}, false
}

var (
	cacheRootMu       sync.Mutex
	cacheRootOverride string
)

// SetUserCacheDir makes UserCacheDir return dir: the front end that
// starts the privileged helper passes its own cache dir along, since
// pkexec drops the environment (XDG_CACHE_HOME).
func SetUserCacheDir(dir string) {
	cacheRootMu.Lock()
	cacheRootOverride = dir
	cacheRootMu.Unlock()
}

// UserCacheDir is os.UserCacheDir for the person wheelhouse works for: as
// root through pkexec or sudo, the invoking user's cache, not root's, so
// the firmware downloaded once is found again and nothing of wheelhouse's
// ends up under /root.
func UserCacheDir() (string, error) {
	cacheRootMu.Lock()
	override := cacheRootOverride
	cacheRootMu.Unlock()
	if override != "" {
		return override, nil
	}
	if inv, ok := InvokingUser(); ok {
		if runtime.GOOS == "darwin" {
			return filepath.Join(inv.Home, "Library", "Caches"), nil
		}
		return filepath.Join(inv.Home, ".cache"), nil
	}
	return os.UserCacheDir()
}

// AppCacheDir is wheelhouse's own directory in UserCacheDir.
func AppCacheDir() (string, error) {
	root, err := UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "wheelhouse"), nil
}

// GiveCacheToInvoker hands what a root run created in the invoking user's
// cache back to them (so they can read and delete it as themselves). A
// no-op unless running as root for someone.
func GiveCacheToInvoker() {
	inv, ok := InvokingUser()
	if !ok {
		return
	}
	root, err := UserCacheDir()
	if err != nil {
		return
	}
	// The cache root itself, when this run created it in their home
	// (~/.cache; ~/Library/Caches always exists on macOS).
	if filepath.Dir(root) == filepath.Clean(inv.Home) {
		lchownIfRoot(root, inv)
	}
	app := filepath.Join(root, "wheelhouse")
	_ = filepath.WalkDir(app, func(path string, _ fs.DirEntry, err error) error {
		if err == nil {
			lchownIfRoot(path, inv)
		}
		return nil
	})
}
