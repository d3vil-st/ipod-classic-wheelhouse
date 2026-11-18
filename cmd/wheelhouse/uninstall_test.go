// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

func TestUninstallAsksAndKeepsProgram(t *testing.T) {
	root := t.TempDir()
	platform.SetUserCacheDir(root)
	defer platform.SetUserCacheDir("")
	// Never the real rule (removing it would ask for the password).
	defer func(old string) { platform.UdevRulePath = old }(platform.UdevRulePath)
	platform.UdevRulePath = filepath.Join(root, "absent.rules")
	cache := filepath.Join(root, "wheelhouse", "osos")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}

	// No terminal, no --yes: refuses, removes nothing.
	var out bytes.Buffer
	if err := uninstall(strings.NewReader(""), &out, false, false, true); err == nil {
		t.Fatal("uninstall without a terminal or --yes went ahead")
	}
	// "n" at the prompt: nothing removed.
	if err := uninstall(strings.NewReader("n\n"), &out, true, false, true); err == nil {
		t.Fatal("answering n went ahead")
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("cache removed without consent: %v", err)
	}
	// "y": the cache goes; the program stays (--keep-program).
	out.Reset()
	if err := uninstall(strings.NewReader("y\n"), &out, true, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "wheelhouse")); !os.IsNotExist(err) {
		t.Fatalf("cache still there: %v", err)
	}
	if strings.Contains(out.String(), "The program itself") {
		t.Fatalf("--keep-program listed the program:\n%s", out.String())
	}
	self, _ := os.Executable()
	if _, err := os.Stat(self); err != nil {
		t.Fatalf("the test binary went: %v", err)
	}
}
