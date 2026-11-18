// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestConfirmFlash(t *testing.T) {
	cases := []struct {
		name        string
		input       string
		interactive bool
		yes         bool
		ok          bool
	}{
		{"--yes skips prompt", "", false, true, true},
		{"--yes interactive", "", true, true, true},
		{"no tty, no --yes", "yes\n", false, false, false},
		{"typed yes", "yes\n", true, false, true},
		{"typed yes, spaces", "  yes  \n", true, false, true},
		{"typed yes, no newline (EOF)", "yes", true, false, true},
		{"typed y", "y\n", true, false, false},
		{"typed YES", "YES\n", true, false, false},
		{"empty line", "\n", true, false, false},
		{"EOF", "", true, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			err := confirmFlash(strings.NewReader(c.input), &out, c.interactive, c.yes, "install")
			if c.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !c.ok && !errors.Is(err, errNotConfirmed) {
				t.Fatalf("want errNotConfirmed, got %v", err)
			}
			if c.yes && out.Len() != 0 {
				t.Fatalf("--yes must not prompt, got %q", out.String())
			}
		})
	}
}
