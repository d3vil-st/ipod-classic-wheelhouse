// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLeftoversCache(t *testing.T) {
	root := t.TempDir()
	SetUserCacheDir(root)
	defer SetUserCacheDir("")
	// Never the real rule (removing it would ask for the password).
	defer func(old string) { UdevRulePath = old }(UdevRulePath)
	UdevRulePath = filepath.Join(root, "absent.rules")
	if dir, _ := AppCacheDir(); dir != filepath.Join(root, "wheelhouse") {
		t.Fatalf("AppCacheDir = %s", dir)
	}
	for _, it := range Leftovers() {
		if !it.Root {
			t.Fatalf("no cache yet, but Leftovers lists %+v", it)
		}
	}
	ipsw := filepath.Join(root, "wheelhouse", "ipsw")
	if err := os.MkdirAll(ipsw, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ipsw, "a.ipsw"), make([]byte, 3<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	var cache *Leftover
	items := Leftovers()
	for i := range items {
		if !items[i].Root {
			cache = &items[i]
		}
	}
	if cache == nil || cache.Bytes != 3<<20 {
		t.Fatalf("Leftovers = %+v", items)
	}
	if err := RemoveLeftovers([]Leftover{*cache}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "wheelhouse")); !os.IsNotExist(err) {
		t.Fatalf("cache still there: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("the user's cache dir itself must stay: %v", err)
	}
}

func TestNotRootForAnyone(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	t.Setenv("PKEXEC_UID", "1")
	t.Setenv("SUDO_UID", "1")
	if _, ok := InvokingUser(); ok {
		t.Fatal("a non-root process works for nobody else")
	}
	want, _ := os.UserCacheDir()
	if got, _ := UserCacheDir(); got != want {
		t.Fatalf("UserCacheDir = %s; want %s", got, want)
	}
}
