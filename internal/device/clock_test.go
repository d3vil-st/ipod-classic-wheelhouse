// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"encoding/hex"
	"testing"
	"time"
)

// The 12 bytes match bluewheel flash.py's clock_payload for the same time.
func TestClockPayload(t *testing.T) {
	for _, c := range []struct {
		offset int
		want   string
	}{
		{3600, "07ea01390417280500000000"},
		{-5*3600 - 1800, "07ea0139ea17280500000000"},
	} {
		at := time.Date(2026, 11, 10, 23, 40, 5, 0, time.FixedZone("", c.offset))
		p := ClockPayload(at)
		if got := hex.EncodeToString(p); got != c.want {
			t.Errorf("offset %d: % x, want %s", c.offset, p, c.want)
		}
		back, err := ClockTime(p)
		if err != nil || !back.Equal(at) {
			t.Errorf("offset %d: ClockTime = %v, %v; want %v", c.offset, back, err, at)
		}
	}
	if s := FormatClock(ClockPayload(time.Date(2026, 11, 10, 23, 40, 5, 0, time.FixedZone("", -5*3600-1800)))); s != "2026-11-10 23:40:05 UTC-5:30" {
		t.Errorf("FormatClock = %q", s)
	}
}
